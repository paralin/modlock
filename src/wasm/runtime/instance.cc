//go:build deps_only

#include "wasm/runtime/instance.h"

#include <algorithm>
#include <array>
#include <chrono>
#include <cstring>
#include <format>
#include <future>
#include <utility>
#include <variant>

#if defined(_WIN32)
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#else
#include <time.h>
#endif

namespace modlock::wasm {
namespace {

// kMaxNamedService bounds the service and method a report names.
constexpr size_t kMaxNamedService = 96;

// HostCallName names a call the mod made for its budget's reports. A
// CallService also names the service method it reached, as "CallService
// arena.match/finish", since each service does its own work. The mod chose
// those names, so one that is long or not plain is left out of the log.
std::string HostCallName(const Call& call) {
  ServiceCall asked;
  if (call.method() != "CallService" || !asked.ParseFromString(call.request())) {
    return call.method();
  }
  const auto name = std::format("{}/{}", asked.service(), asked.method());
  const bool plain = std::ranges::all_of(name, [](char c) {
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' ||
           c == '/' || c == '-' || c == '_';
  });
  return plain && name.size() <= kMaxNamedService ? "CallService " + name : call.method();
}

// EventName names call for its budget's reports. A Serve event also names
// the service method it carries, as "Serve arena.match/control", since one
// mod may serve many methods and each may run long for its own reason.
std::string EventName(const Call& call) {
  if (call.method() != "Serve") {
    return call.method();
  }
  ServiceCall served;
  if (!served.ParseFromString(call.request())) {
    return call.method();
  }
  return std::format("Serve {}/{}", served.service(), served.method());
}

// Export returns instance's export name, or nothing when it has no T of that
// name.
template <typename T>
std::optional<T> Export(wasmtime::Instance& instance, wasmtime::Store& store,
                        std::string_view name) {
  auto exported = instance.get(store.context(), name);
  auto* found = exported ? std::get_if<T>(&*exported) : nullptr;
  return found ? std::optional<T>(*found) : std::nullopt;
}

// ThreadTime returns the processor time the calling thread has used, in user
// and kernel mode. Time it spends blocked, preempted or waiting for memory
// paged in from disk is not in it.
std::chrono::nanoseconds ThreadTime() {
#if defined(_WIN32)
  // Read the thread's processor time.
  FILETIME creation, exit, kernel, user;
  GetThreadTimes(GetCurrentThread(), &creation, &exit, &kernel, &user);
  auto hundreds = [](FILETIME time) {
    return (uint64_t{time.dwHighDateTime} << 32) | time.dwLowDateTime;
  };
  return std::chrono::nanoseconds{(hundreds(kernel) + hundreds(user)) * 100};
#else
  timespec now{};
  clock_gettime(CLOCK_THREAD_CPUTIME_ID, &now);
  return std::chrono::seconds{now.tv_sec} + std::chrono::nanoseconds{now.tv_nsec};
#endif
}

// Bytes returns the mod memory range [data, data + size), or nullopt when the
// range leaves memory.
std::optional<std::span<uint8_t>> Bytes(wasmtime::Span<uint8_t> memory, uint32_t data,
                                        uint32_t size) {
  if (uint64_t{data} + size > memory.size()) {
    return std::nullopt;
  }
  return std::span<uint8_t>(memory.data() + data, size);
}

// CallerBytes resolves a range of the calling mod's exported memory.
std::optional<std::span<uint8_t>> CallerBytes(wasmtime::Caller& caller, uint32_t data,
                                              uint32_t size) {
  // Find the caller's exported memory.
  auto exported = caller.get_export("memory");
  if (!exported) {
    return std::nullopt;
  }
  auto* memory = std::get_if<wasmtime::Memory>(&*exported);
  if (!memory) {
    return std::nullopt;
  }
  return Bytes(memory->data(caller.context()), data, size);
}

// PrintBytes is the WASI callback that hands the Print at data what a mod wrote
// to standard output, or to standard error when Error is true. It reports every
// byte written, since a mod whose output is left out runs on.
template <bool Error>
ptrdiff_t PrintBytes(void* data, const unsigned char* bytes, size_t size) {
  (*static_cast<const Instance::Print*>(data))(
      Error, std::string_view(reinterpret_cast<const char*>(bytes), size));
  return static_cast<ptrdiff_t>(size);
}

}  // namespace

Instance::Instance(Runtime& runtime, const Limits& limits, HostCall host_call, Print print)
    : runtime_(runtime),
      limits_(limits),
      host_call_(std::move(host_call)),
      print_(std::move(print)),
      store_(runtime.Engine()) {
  // Bound linear memory, table elements, instances, tables and memories so a
  // mod cannot exceed limits_.memory_bytes via multiple linear memories or
  // unbounded table growth.
  store_.limiter(limits_.memory_bytes, 65536, 1, 16, 1);

  // The epoch deadline arrives no sooner than the budget can be spent, since
  // the thread uses at most one second of processor time per second. A call
  // with budget left runs on to a new deadline; one without traps.
  // A call past limits_.sample_after also gets a callback on every tick, which
  // samples it.
  store_.epoch_deadline_callback(
      [this](wasmtime::Store::Context context,
             uint64_t& delta) -> wasmtime::Result<wasmtime::DeadlineKind> {
        if (Left() <= Left().zero()) {
          return wasmtime::Error("the time budget is spent");
        }
        if (limits_.stop.stop_requested()) {
          return wasmtime::Error("the instance was stopped");
        }
        Sample(context);
        delta = NextTicks();
        return wasmtime::DeadlineKind::Continue;
      });
}

Instance::~Instance() = default;

std::expected<std::unique_ptr<Instance>, std::string> Instance::Load(
    Runtime& runtime, std::span<const uint8_t> module, const Limits& limits, HostCall host_call,
    Print print) {
  std::unique_ptr<Instance> instance(
      new Instance(runtime, limits, std::move(host_call), std::move(print)));
  if (auto instantiated = instance->Instantiate(module); !instantiated) {
    return std::unexpected(instantiated.error());
  }
  return instance;
}

std::expected<void, std::string> Instance::Instantiate(std::span<const uint8_t> module) {
  // Compile the module, or share the copy another instance compiled.
  auto compiled = runtime_.Compile(module);
  if (!compiled) {
    return std::unexpected(compiled.error());
  }
  module_ = std::move(*compiled);

  // Give the mod standard output and error and nothing else from WASI.
  wasmtime::WasiConfig wasi;
  if (print_) {
    wasi_config_set_stdout_custom(wasi.capi(), PrintBytes<false>, &print_, nullptr);
    wasi_config_set_stderr_custom(wasi.capi(), PrintBytes<true>, &print_, nullptr);
  } else {
    wasi.inherit_stdout();
    wasi.inherit_stderr();
  }
  if (auto set = store_.context().set_wasi(std::move(wasi)); !set) {
    return std::unexpected("cannot configure WASI: " + set.err().message());
  }

  // Link WASI and the modlock imports, then instantiate.
  wasmtime::Linker linker(runtime_.Engine());
  if (auto defined = linker.define_wasi(); !defined) {
    return std::unexpected("cannot define WASI: " + defined.err().message());
  }
  if (auto defined = DefinePoll(linker); !defined) {
    return defined;
  }
  if (auto defined = DefineImports(linker); !defined) {
    return defined;
  }
  SetBudget("initialization", limits_.start_budget);
  auto instance = linker.instantiate(store_.context(), *module_);
  if (!instance) {
    return std::unexpected("cannot instantiate the mod: " + instance.err().message());
  }

  // Find the memory and the event entry point the boundary needs.
  auto exports = instance.ok();
  memory_ = Export<wasmtime::Memory>(exports, store_, "memory");
  event_ = Export<wasmtime::Func>(exports, store_, "modlock_event");
  if (!memory_ || !event_) {
    return std::unexpected("the mod must export memory and modlock_event");
  }

  // Finishing the samples can run the mod again, so it stays busy until then.
  busy_ = true;
  auto initialized = Initialize(exports);
  if (initialized) {
    FinishSamples();
  }
  busy_ = false;
  if (!initialized) {
    return initialized;
  }
  if (!sample_flag_ && limits_.sample_after > limits_.sample_after.zero()) {
    PrepareSampler();
  }
  return {};
}

std::expected<void, std::string> Instance::Initialize(wasmtime::Instance& exports) {
  // Run the reactor's initialization.
  if (auto initialize = Export<wasmtime::Func>(exports, store_, "_initialize")) {
    if (auto initialized = initialize->call(store_.context(), {}); !initialized) {
      return std::unexpected(Stop(initialized.err().message()));
    }
  }

  // An interpreter samples its own stack, so ask where it reads the request.
  auto samples = Export<wasmtime::Func>(exports, store_, "modlock_samples");
  auto flag = Export<wasmtime::Func>(exports, store_, "modlock_sample_flag");
  if (!samples || !flag) {
    return {};
  }
  if (auto typed = flag->typed<std::tuple<>, uint32_t>(store_.context())) {
    if (auto address = typed.ok_ref().call(store_.context(), {})) {
      sample_flag_ = address.ok();
      samples_func_ = *samples;
    }
  }
  return {};
}

std::expected<void, std::string> Instance::DefinePoll(wasmtime::Linker& linker) {
  // Replace the function define_wasi linked, and allow no other replacement.
  linker.allow_shadowing(true);
  auto poll = linker.func_wrap(
      "wasi_snapshot_preview1", "poll_oneoff",
      [](wasmtime::Caller caller, uint32_t subscriptions, uint32_t events, uint32_t count,
         uint32_t result) { return PollImport(caller, subscriptions, events, count, result); });
  linker.allow_shadowing(false);
  if (!poll) {
    return std::unexpected("cannot define poll_oneoff: " + poll.err().message());
  }
  return {};
}

uint32_t Instance::PollImport(wasmtime::Caller& caller, uint32_t subscriptions, uint32_t events,
                              uint32_t count, uint32_t result) {
  // Lay the records out as WASI preview 1 does: a subscription is its user
  // data, then a tag that names its kind, and an event is the user data, an
  // error and that kind.
  constexpr uint32_t kSubscriptionSize = 48;
  constexpr uint32_t kEventSize = 32;
  constexpr uint32_t kUserDataSize = 8;
  constexpr uint32_t kEventKind = 10;
  constexpr uint32_t kSuccess = 0;
  constexpr uint32_t kFault = 21;
  constexpr uint32_t kInvalid = 28;

  // Find the records in the mod's memory.
  if (count == 0) {
    return kInvalid;
  }
  if (count > UINT32_MAX / kSubscriptionSize) {
    return kFault;
  }
  const auto in = CallerBytes(caller, subscriptions, count * kSubscriptionSize);
  const auto out = CallerBytes(caller, events, count * kEventSize);
  const auto written = CallerBytes(caller, result, sizeof(count));
  if (!in || !out || !written) {
    return kFault;
  }

  // Answer each subscription with its event.
  for (uint32_t i = 0; i < count; ++i) {
    const uint8_t* subscription = in->data() + size_t{i} * kSubscriptionSize;
    std::array<uint8_t, kEventSize> event{};
    std::memcpy(event.data(), subscription, kUserDataSize);
    event[kEventKind] = subscription[kUserDataSize];
    std::memcpy(out->data() + size_t{i} * kEventSize, event.data(), kEventSize);
  }
  std::memcpy(written->data(), &count, sizeof(count));
  return kSuccess;
}

std::expected<void, std::string> Instance::DefineImports(wasmtime::Linker& linker) {
  // Define the host call and host read imports.
  auto call = linker.func_wrap("modlock", "host_call",
                               [this](wasmtime::Caller caller, uint32_t data, uint32_t size) {
                                 return HostCallImport(caller, data, size);
                               });
  if (!call) {
    return std::unexpected("cannot define host_call: " + call.err().message());
  }
  auto read = linker.func_wrap("modlock", "host_read",
                               [this](wasmtime::Caller caller, uint32_t data, uint32_t size) {
                                 return HostReadImport(caller, data, size);
                               });
  if (!read) {
    return std::unexpected("cannot define host_read: " + read.err().message());
  }
  return {};
}

std::expected<Reply, std::string> Instance::Deliver(const Call& call) {
  // Handle one event at a time, and none after a failure.
  if (failure_) {
    return std::unexpected(*failure_);
  }
  if (busy_) {
    return std::unexpected("the mod is already handling an event");
  }

  // Call the mod, which copies the call out with host_read.
  auto typed = event_->typed<uint32_t, uint64_t>(store_.context());
  if (!typed) {
    return std::unexpected(Fail("modlock_event must take i32 and return i64"));
  }

  // Pass the call, timing the mod within its budget. An interpreter hands over
  // its samples through another export, which can call the host as the event
  // does, so the mod stays busy until that returns too.
  call.SerializeToString(&pending_);
  SetBudget(EventName(call),
            call.method() == "Start" ? limits_.start_budget : limits_.event_budget);
  busy_ = true;
  auto called = typed.ok_ref().call(store_.context(), static_cast<uint32_t>(pending_.size()));
  budget_.spent = ThreadTime() - budget_.began;
  budget_.memory_bytes = MemoryBytes();
  pending_.clear();
  if (called) {
    FinishSamples();
  }
  busy_ = false;
  if (!called) {
    return std::unexpected(Stop(called.err().message()));
  }

  // Decode the reply the mod left in its memory.
  const uint64_t packed = called.ok();
  Reply reply;
  if (packed == 0) {
    return reply;
  }
  auto bytes = Bytes(memory_->data(store_.context()), static_cast<uint32_t>(packed >> 32),
                     static_cast<uint32_t>(packed));
  if (!bytes) {
    return std::unexpected(Fail("modlock_event returned a reply outside memory"));
  }
  if (!reply.ParseFromArray(bytes->data(), static_cast<int>(bytes->size()))) {
    return std::unexpected(Fail("modlock_event returned an invalid Reply"));
  }
  return reply;
}

wasmtime::Result<uint32_t, wasmtime::Trap> Instance::HostCallImport(wasmtime::Caller caller,
                                                                    uint32_t data, uint32_t size) {
  // Decode the call from mod memory.
  auto bytes = CallerBytes(caller, data, size);
  if (!bytes) {
    return wasmtime::Trap("modlock.host_call: the call is outside memory");
  }
  Call call;
  if (!call.ParseFromArray(bytes->data(), static_cast<int>(bytes->size()))) {
    return wasmtime::Trap("modlock.host_call: invalid Call");
  }

  // Answer it and hold the encoded reply for host_read. The host's work
  // counts against the budget, in thread time, but the call leaves the epoch
  // deadline as it was: epochs count time on the clock, which thread time never
  // passes, so the deadline comes no later than the budget's end, and its
  // callback stops a mod past the budget or sets the next deadline. A new
  // deadline here would let a mod that keeps calling put off a requested stop,
  // and would cost each call a read of thread time, which is a request to
  // another process under Wine. The report times each call on the steady clock,
  // since Wine answers thread time in 10 ms steps that round most calls to 0 or
  // 10.
  const auto entered = std::chrono::steady_clock::now();
  host_call_(call).SerializeToString(&pending_);
  const auto spent = std::chrono::duration_cast<std::chrono::nanoseconds>(
      std::chrono::steady_clock::now() - entered);
  budget_.host += spent;
  if (spent > budget_.slowest_time) {
    budget_.slowest = HostCallName(call);
    budget_.slowest_time = spent;
  }
  return static_cast<uint32_t>(pending_.size());
}

wasmtime::Result<std::monostate, wasmtime::Trap> Instance::HostReadImport(wasmtime::Caller caller,
                                                                          uint32_t data,
                                                                          uint32_t size) {
  // Copy the pending call into the mod's buffer.
  if (size != pending_.size()) {
    return wasmtime::Trap("modlock.host_read: the size differs from the pending message");
  }
  auto bytes = CallerBytes(caller, data, size);
  if (!bytes) {
    return wasmtime::Trap("modlock.host_read: the buffer is outside memory");
  }
  std::memcpy(bytes->data(), pending_.data(), size);
  pending_.clear();
  return std::monostate{};
}

void Instance::SetBudget(std::string call, std::chrono::milliseconds limit) {
  budget_ = {.call = std::move(call),
             .limit = limit,
             .began = ThreadTime(),
             .started = std::chrono::steady_clock::now()};
  sampled_ = false;
  guest_.reset();
  last_sample_ = budget_.began;
  samples_.Clear();
  ArmDeadline();
}

std::chrono::nanoseconds Instance::Left() const {
  return budget_.limit - (ThreadTime() - budget_.began);
}

std::chrono::nanoseconds Instance::Ran() const {
  return std::min<std::chrono::nanoseconds>(ThreadTime() - budget_.began,
                                            std::chrono::steady_clock::now() - budget_.started);
}

uint64_t Instance::Ticks(std::chrono::nanoseconds left) {
  if (left <= left.zero()) {
    return 0;
  }
  return static_cast<uint64_t>((left + kEpochTick - std::chrono::nanoseconds{1}) / kEpochTick);
}

uint64_t Instance::NextTicks() const {
  // Wake for the sample when the call is not due one yet, and on every tick
  // once it is.
  const auto ticks = Ticks(Left());
  if (limits_.stop.stop_possible()) {
    return std::min<uint64_t>(ticks, 1);
  }
  if (limits_.sample_after <= limits_.sample_after.zero()) {
    return ticks;
  }
  const auto until = limits_.sample_after - Ran();
  return std::min(ticks, std::max<uint64_t>(Ticks(until), 1));
}

void Instance::ArmDeadline() {
  store_.context().set_epoch_deadline(NextTicks());
}

void Instance::Sample(wasmtime::Store::Context context) {
  if (limits_.sample_after <= limits_.sample_after.zero() || Ran() < limits_.sample_after) {
    return;
  }
  sampled_ = true;

  // Ask an interpreter for its own stack at its next poll.
  if (sample_flag_) {
    if (auto flag = Bytes(memory_->data(context), *sample_flag_, 4)) {
      const uint32_t due = 1;
      std::memcpy(flag->data(), &due, sizeof(due));
    }
    return;
  }

  // Record the Wasm stack of any other module, once its sampler is built.
  if (!guest_) {
    if (!spare_.valid() || spare_.wait_for(std::chrono::seconds{0}) != std::future_status::ready) {
      return;
    }
    guest_ = spare_.get();
    PrepareSampler();
  }
  const auto now = ThreadTime();
  guest_->Sample(store_, now - last_sample_);
  last_sample_ = now;
}

void Instance::PrepareSampler() {
  spare_ = std::async(std::launch::async, [engine = runtime_.Engine(), module = module_] {
    return std::make_unique<GuestSampler>(engine, *module);
  });
}

void Instance::FinishSamples() {
  if (!sampled_) {
    return;
  }
  sampled_ = false;
  StackTally tally;

  // Take an interpreter's counted stacks, and clear its request.
  if (sample_flag_) {
    if (auto flag = Bytes(memory_->data(store_.context()), *sample_flag_, 4)) {
      const uint32_t none = 0;
      std::memcpy(flag->data(), &none, sizeof(none));
    }
    auto typed = samples_func_->typed<std::tuple<>, uint64_t>(store_.context());
    if (!typed) {
      return;
    }
    auto packed = typed.ok_ref().call(store_.context(), {});
    if (!packed || packed.ok() == 0) {
      return;
    }
    auto bytes = Bytes(memory_->data(store_.context()), static_cast<uint32_t>(packed.ok() >> 32),
                       static_cast<uint32_t>(packed.ok()));
    profile::StackSamples counted;
    if (bytes && counted.ParseFromArray(bytes->data(), static_cast<int>(bytes->size()))) {
      tally.Add(counted);
    }
  } else if (guest_) {
    tally.Add(guest_->Finish());
    guest_.reset();
  }
  samples_ = tally.Take();
}

profile::SlowFrame Instance::Describe() const {
  using std::chrono::duration_cast;
  using std::chrono::microseconds;
  profile::SlowFrame frame;
  frame.set_took_micros(duration_cast<microseconds>(budget_.spent).count());
  frame.set_host_micros(duration_cast<microseconds>(budget_.host).count());
  frame.set_slowest_host_call(budget_.slowest);
  frame.set_slowest_host_call_micros(duration_cast<microseconds>(budget_.slowest_time).count());
  frame.set_wasm_memory_bytes(budget_.memory_bytes);
  *frame.mutable_samples() = samples_;
  return frame;
}

std::string Instance::Report() const {
  return std::format("{} took {}", budget_.call, Spent());
}

std::string Instance::Spent() const {
  // Report the time spent and the host calls' share.
  using std::chrono::duration_cast;
  using std::chrono::milliseconds;
  auto text = std::format("{} ms", duration_cast<milliseconds>(budget_.spent).count());
  if (budget_.host > budget_.host.zero()) {
    text += std::format(", {} ms of it in host calls, the slowest {} at {} ms",
                        duration_cast<milliseconds>(budget_.host).count(), budget_.slowest,
                        duration_cast<milliseconds>(budget_.slowest_time).count());
  }
  return text;
}

std::string Instance::Stop(std::string trap) {
  budget_.spent = ThreadTime() - budget_.began;
  if (budget_.spent < budget_.limit) {
    return Fail(std::move(trap));
  }
  return Fail(std::format("{} ran past its {} ms budget: {}", budget_.call, budget_.limit.count(),
                          Spent()));
}

std::string Instance::Fail(std::string reason) {
  failure_ = reason;
  return reason;
}

}  // namespace modlock::wasm
