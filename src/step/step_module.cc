#include "modlock/step/step_module.h"

#include <bit>
#include <cmath>
#include <cstring>
#include <utility>
#include <wasmtime.hh>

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
  static_cast<void>(config.cache_load_default());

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

// Exports are one instance's exports a step uses.
struct Exports {
  wasmtime::Memory memory;
  wasmtime::Func io;
  wasmtime::Func step;
};

// Resolve finds the exports a step module must have.
std::expected<Exports, std::string> Resolve(wasmtime::Store::Context context,
                                            wasmtime::Instance& instance) {
  // Find each export by name and kind.
  auto memory = instance.get(context, "memory");
  auto io = instance.get(context, "step_io");
  auto step = instance.get(context, "step");
  auto* memory_export = memory ? std::get_if<wasmtime::Memory>(&*memory) : nullptr;
  auto* io_export = io ? std::get_if<wasmtime::Func>(&*io) : nullptr;
  auto* step_export = step ? std::get_if<wasmtime::Func>(&*step) : nullptr;
  if (!memory_export) {
    return std::unexpected("the step module exports no memory");
  }
  if (!io_export) {
    return std::unexpected("the step module exports no step_io function");
  }
  if (!step_export) {
    return std::unexpected("the step module exports no step function");
  }
  return Exports{.memory = *memory_export, .io = *io_export, .step = *step_export};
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

}  // namespace

struct StepEngine::Impl {
  wasmtime::Engine engine;
};

StepEngine::StepEngine(Traps traps)
    : impl_(std::make_unique<Impl>(Impl{.engine = wasmtime::Engine(StepConfig(traps))})) {}

StepEngine::StepEngine(StepEngine&&) noexcept = default;
StepEngine& StepEngine::operator=(StepEngine&&) noexcept = default;
StepEngine::~StepEngine() = default;

struct StepModule::Impl {
  // engine is a handle that keeps the engine alive while the module is.
  mutable wasmtime::Engine engine;
  wasmtime::Module module;
  Digest digest;
};

StepModule::StepModule(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

StepModule::StepModule(StepModule&&) noexcept = default;
StepModule& StepModule::operator=(StepModule&&) noexcept = default;
StepModule::~StepModule() = default;

std::expected<StepModule, std::string> StepModule::Load(const StepEngine& engine,
                                                        std::span<const uint8_t> bytes) {
  // Compile the module; it may import nothing, so it reads only its input.
  wasmtime::Engine handle = engine.impl_->engine;
  auto compiled = wasmtime::Module::compile(
      handle, wasmtime::Span<uint8_t>(const_cast<uint8_t*>(bytes.data()), bytes.size()));
  if (!compiled) {
    return std::unexpected("the step module does not compile: " + compiled.err().message());
  }
  if (compiled.ok_ref().imports().size() != 0) {
    return std::unexpected("the step module imports functions or memory");
  }

  // Instantiate it once to check its exports, so a bad module fails here
  // rather than on a player's first command.
  wasmtime::Store store(handle);
  auto context = store.context();
  static_cast<void>(context.set_fuel(kFuel));
  auto instance = wasmtime::Instance::create(context, compiled.ok_ref(), {});
  if (!instance) {
    return std::unexpected("the step module does not start: " + instance.err().message());
  }
  if (auto exports = Resolve(context, instance.ok_ref()); !exports) {
    return std::unexpected(exports.error());
  }
  return StepModule(std::make_unique<Impl>(Impl{.engine = std::move(handle),
                                                .module = std::move(compiled.ok_ref()),
                                                .digest = DigestOf(bytes)}));
}

const Digest& StepModule::digest() const {
  return impl_->digest;
}

std::expected<void, std::string> StepModule::Step(const Command& command, Motion& motion,
                                                  State& state) const {
  // A fresh store and instance per step, with the full fuel budget and the
  // memory limit, keep anything but the state block from carrying over.
  wasmtime::Store store(impl_->engine);
  store.limiter(kMemoryBytes, -1, 1, -1, 1);
  auto context = store.context();
  if (auto fueled = context.set_fuel(kFuel); !fueled) {
    return std::unexpected("the step cannot be fueled: " + fueled.err().message());
  }
  auto instance = wasmtime::Instance::create(context, impl_->module, {});
  if (!instance) {
    return std::unexpected("the step module does not start: " + instance.err().message());
  }
  auto exports = Resolve(context, instance.ok_ref());
  if (!exports) {
    return std::unexpected(exports.error());
  }

  // Find the exchange region inside the module's memory.
  auto address = exports->io.call(context, {});
  if (!address) {
    return std::unexpected("step_io failed: " + address.err().message());
  }
  if (address.ok_ref().size() != 1 || address.ok_ref()[0].kind() != wasmtime::ValKind::I32) {
    return std::unexpected("step_io does not return an i32 address");
  }
  const auto offset = static_cast<uint32_t>(address.ok_ref()[0].i32());
  auto memory = exports->memory.data(context);
  if (offset > memory.size() || memory.size() - offset < kIoSize) {
    return std::unexpected("step_io's region lies outside the module's memory");
  }

  // Write the command, the motion and the state into it.
  auto* region = memory.data() + offset;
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

  // Step.
  if (auto stepped = exports->step.call(context, {}); !stepped) {
    const auto& error = stepped.err();
    const auto* trap = std::get_if<wasmtime::Trap>(&error.data);
    if (trap && trap->code() == WASMTIME_TRAP_CODE_OUT_OF_FUEL) {
      return std::unexpected("the step ran past its fuel");
    }
    return std::unexpected("the step trapped: " + error.message());
  }

  // Read the result back; the step may have grown the memory.
  memory = exports->memory.data(context);
  region = memory.data() + offset;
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

}  // namespace modlock::step
