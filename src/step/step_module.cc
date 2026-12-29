#include "modlock/step/step_module.h"

#include <bit>
#include <cmath>
#include <cstring>
#include <format>
#include <optional>
#include <string_view>
#include <utility>
#include <wasmtime.hh>

#include "wasm/runtime/module_cache.h"

namespace modlock::step {
namespace {

// kPoolSlots bounds the steps that run at once across the modules of one
// engine; the game steps one hero at a time.
constexpr uint32_t kPoolSlots = 16;

// StepConfig pins the engine settings that make a step deterministic, and
// is the one place they are set. A player's game that predicts with the same
// module builds its engine from this function, at the same Wasmtime version,
// so both sides compute the same results: NaN results are canonical rather
// than whatever the CPU produced, relaxed SIMD (whose fused multiply-add and
// rounding differ between machines) and threads are off, and fuel, not a
// clock, bounds a step.
//
// Memory accesses are bounds-checked in code rather than caught by guard
// pages, and each memory reserves only kMemoryBytes of address space, which
// suits a game process; traps decides only whether a trap reaches Wasmtime
// through a signal or an explicit check.
wasmtime::Config StepConfig(Traps traps) {
  wasmtime::Config config;
  config.strategy(wasmtime::Strategy::Cranelift);
  config.cranelift_nan_canonicalization(true);
  config.wasm_relaxed_simd(false);
  config.wasm_threads(false);
  config.shared_memory(false);
  config.consume_fuel(true);
  config.max_wasm_stack(kStackBytes);
  config.signals_based_traps(traps == Traps::kSignals);
  config.memory_reservation(kMemoryBytes);
  config.memory_reservation_for_growth(0);
  config.memory_guard_size(0);

  // Each step instantiates the module afresh, so instances come from a pool
  // that keeps their memory mapped. The pool holds kPoolSlots instances at
  // once; a step that finds it full fails like any other, and the game's own
  // movement takes that hero.
  wasmtime::PoolAllocationConfig pool;
  pool.total_core_instances(kPoolSlots);
  pool.total_memories(kPoolSlots);
  pool.total_tables(kPoolSlots);
  pool.max_memory_size(kMemoryBytes);
  config.pooling_allocation_strategy(pool);
  return config;
}

// Exports are one instance's exports a step uses; view is null when the
// module has none.
struct Exports {
  wasmtime::Memory memory;
  wasmtime::Func io;
  wasmtime::Func step;
  std::optional<wasmtime::Func> view;
};

// Resolve finds the exports a step module must have, and its view export
// when it has one.
std::expected<Exports, std::string> Resolve(wasmtime::Store::Context context,
                                            wasmtime::Instance& instance) {
  // Find each export by name and kind.
  auto memory = instance.get(context, "memory");
  auto io = instance.get(context, "step_io");
  auto step = instance.get(context, "step");
  auto view = instance.get(context, "view");
  auto* memory_export = memory ? std::get_if<wasmtime::Memory>(&*memory) : nullptr;
  auto* io_export = io ? std::get_if<wasmtime::Func>(&*io) : nullptr;
  auto* step_export = step ? std::get_if<wasmtime::Func>(&*step) : nullptr;
  auto* view_export = view ? std::get_if<wasmtime::Func>(&*view) : nullptr;
  if (!memory_export) {
    return std::unexpected("the step module exports no memory");
  }
  if (!io_export) {
    return std::unexpected("the step module exports no step_io function");
  }
  if (!step_export) {
    return std::unexpected("the step module exports no step function");
  }
  if (view && !view_export) {
    return std::unexpected("the step module's view export is not a function");
  }
  Exports exports{.memory = *memory_export, .io = *io_export, .step = *step_export};
  if (view_export) {
    exports.view = *view_export;
  }
  return exports;
}

// Put and Get copy one little-endian field in or out of the region.
template <typename T>
void Put(uint8_t* region, size_t offset, const T& value) {
  static_assert(std::endian::native == std::endian::little);
  std::memcpy(region + offset, &value, sizeof(T));
}

template <typename T>
T Get(const uint8_t* region, size_t offset) {
  T value;
  std::memcpy(&value, region + offset, sizeof(T));
  return value;
}

// Finite reports whether every component of v is a finite number.
bool Finite(const std::array<float, 3>& v) {
  return std::isfinite(v[0]) && std::isfinite(v[1]) && std::isfinite(v[2]);
}

// Instance is one fresh instance of a step module, with the full fuel
// budget and the memory limit, so nothing but the state block carries over
// from one call to the next.
class Instance {
 public:
  explicit Instance(wasmtime::Engine& engine) : store_(engine) {
    store_.limiter(kMemoryBytes, -1, 1, -1, 1);
  }

  // Start instantiates module and fills its exchange region with the
  // command, the motion and the state.
  std::expected<void, std::string> Start(const wasmtime::Module& module, const Command& command,
                                         const Motion& motion, const State& state) {
    // Fuel and instantiate it.
    auto context = store_.context();
    if (auto fueled = context.set_fuel(kFuel); !fueled) {
      return std::unexpected("the step cannot be fueled: " + fueled.err().message());
    }
    auto instance = wasmtime::Instance::create(context, module, {});
    if (!instance) {
      return std::unexpected("the step module does not start: " + instance.err().message());
    }
    auto exports = Resolve(context, instance.ok_ref());
    if (!exports) {
      return std::unexpected(exports.error());
    }
    exports_ = std::move(*exports);

    // Find the exchange region inside the module's memory.
    auto address = exports_->io.call(context, {});
    if (!address) {
      return std::unexpected("step_io failed: " + address.err().message());
    }
    if (address.ok_ref().size() != 1 || address.ok_ref()[0].kind() != wasmtime::ValKind::I32) {
      return std::unexpected("step_io does not return an i32 address");
    }
    offset_ = static_cast<uint32_t>(address.ok_ref()[0].i32());
    auto memory = exports_->memory.data(context);
    if (offset_ > memory.size() || memory.size() - offset_ < kIoSize) {
      return std::unexpected("step_io's region lies outside the module's memory");
    }

    // Write the command, the motion and the state into it.
    auto* region = memory.data() + offset_;
    Put(region, io::kHeld, command.buttons[0]);
    Put(region, io::kChanged, command.buttons[1]);
    Put(region, io::kScroll, command.buttons[2]);
    Put(region, io::kCommand, command.number);
    Put(region, io::kSeconds, command.seconds);
    Put(region, io::kAngles, command.angles);
    Put(region, io::kForward, command.forward);
    Put(region, io::kLeft, command.left);
    Put(region, io::kUp, command.up);
    Put(region, io::kOrigin, motion.origin);
    Put(region, io::kVelocity, motion.velocity);
    Put(region, io::kGrounded, uint32_t{motion.grounded});
    Put(region, io::kStateSize, state.size);
    std::memcpy(region + io::kState, state.bytes.data(), kStateLimit);
    return {};
  }

  // Call runs one of the started instance's exports, named what for errors.
  std::expected<void, std::string> Call(wasmtime::Func& func, std::string_view what) {
    if (auto called = func.call(store_.context(), {}); !called) {
      const auto& error = called.err();
      const auto* trap = std::get_if<wasmtime::Trap>(&error.data);
      if (trap && trap->code() == WASMTIME_TRAP_CODE_OUT_OF_FUEL) {
        return std::unexpected(std::format("the {} ran past its fuel", what));
      }
      return std::unexpected(std::format("the {} trapped: {}", what, error.message()));
    }
    return {};
  }

  // exports are the started instance's exports.
  Exports& exports() { return *exports_; }

  // region returns the exchange region, read after each call, since a call
  // may grow the memory.
  const uint8_t* region() { return exports_->memory.data(store_.context()).data() + offset_; }

 private:
  wasmtime::Store store_;
  std::optional<Exports> exports_;
  uint32_t offset_ = 0;
};

}  // namespace

struct StepEngine::Impl {
  wasmtime::Engine engine;
  // cache maps or compiles every module of engine.
  wasm::ModuleCache cache;
};

StepEngine::StepEngine(Traps traps) {
  wasmtime::Engine engine(StepConfig(traps));
  wasm::ModuleCache cache(engine, wasm::ModuleCache::DefaultDirectory());
  impl_ = std::make_unique<Impl>(Impl{.engine = std::move(engine), .cache = std::move(cache)});
}

StepEngine::StepEngine(StepEngine&&) noexcept = default;
StepEngine& StepEngine::operator=(StepEngine&&) noexcept = default;
StepEngine::~StepEngine() = default;

struct StepModule::Impl {
  // engine is a handle that keeps the engine alive while the module is.
  mutable wasmtime::Engine engine;
  wasmtime::Module module;
  Digest digest;
  bool has_view = false;
};

StepModule::StepModule(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

StepModule::StepModule(StepModule&&) noexcept = default;
StepModule& StepModule::operator=(StepModule&&) noexcept = default;
StepModule::~StepModule() = default;

std::expected<StepModule, std::string> StepModule::Load(const StepEngine& engine,
                                                        std::span<const uint8_t> bytes) {
  // Map or compile the module; it may import nothing, so it reads only its
  // input.
  wasmtime::Engine handle = engine.impl_->engine;
  auto compiled = engine.impl_->cache.Load(bytes);
  if (!compiled) {
    return std::unexpected("the step module does not compile: " + compiled.error());
  }
  if (compiled->module.imports().size() != 0) {
    return std::unexpected("the step module imports functions or memory");
  }

  // Instantiate it once to check its exports, so a bad module fails here
  // rather than on a player's first command.
  wasmtime::Store store(handle);
  auto context = store.context();
  static_cast<void>(context.set_fuel(kFuel));
  auto instance = wasmtime::Instance::create(context, compiled->module, {});
  if (!instance) {
    return std::unexpected("the step module does not start: " + instance.err().message());
  }
  auto exports = Resolve(context, instance.ok_ref());
  if (!exports) {
    return std::unexpected(exports.error());
  }
  return StepModule(std::make_unique<Impl>(Impl{.engine = std::move(handle),
                                                .module = std::move(compiled->module),
                                                .digest = DigestOf(bytes),
                                                .has_view = exports->view.has_value()}));
}

const Digest& StepModule::digest() const {
  return impl_->digest;
}

bool StepModule::has_view() const {
  return impl_->has_view;
}

std::expected<void, std::string> StepModule::Step(const Command& command, Motion& motion,
                                                  State& state) const {
  // Step in a fresh instance.
  Instance instance(impl_->engine);
  if (auto started = instance.Start(impl_->module, command, motion, state); !started) {
    return started;
  }
  if (auto stepped = instance.Call(instance.exports().step, "step"); !stepped) {
    return stepped;
  }

  // Read the result back.
  const auto* region = instance.region();
  Motion moved{
      .origin = Get<std::array<float, 3>>(region, io::kOrigin),
      .velocity = Get<std::array<float, 3>>(region, io::kVelocity),
      .grounded = Get<uint32_t>(region, io::kGrounded) != 0,
  };
  const auto size = Get<uint32_t>(region, io::kStateSize);
  if (!Finite(moved.origin) || !Finite(moved.velocity)) {
    return std::unexpected("the step returned a position or velocity that is not finite");
  }
  if (size > kStateLimit) {
    return std::unexpected("the step returned a state block over " + std::to_string(kStateLimit) +
                           " bytes");
  }
  motion = moved;
  state.size = size;
  std::memcpy(state.bytes.data(), region + io::kState, size);
  std::memset(state.bytes.data() + size, 0, kStateLimit - size);
  return {};
}

std::expected<Pose, std::string> StepModule::View(const Command& command, const Motion& motion,
                                                  const State& state) const {
  // Run the view in a fresh instance.
  if (!impl_->has_view) {
    return std::unexpected("the step module exports no view function");
  }
  Instance instance(impl_->engine);
  if (auto started = instance.Start(impl_->module, command, motion, state); !started) {
    return std::unexpected(started.error());
  }
  if (auto viewed = instance.Call(*instance.exports().view, "view"); !viewed) {
    return std::unexpected(viewed.error());
  }

  // Read the pose back.
  const auto* region = instance.region();
  Pose pose{.origin = Get<std::array<float, 3>>(region, io::kViewOrigin),
            .angles = Get<std::array<float, 3>>(region, io::kViewAngles)};
  if (!Finite(pose.origin) || !Finite(pose.angles)) {
    return std::unexpected("the view returned a pose that is not finite");
  }
  return pose;
}

}  // namespace modlock::step
