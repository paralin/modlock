#pragma once

#include <chrono>
#include <cstdint>
#include <expected>
#include <functional>
#include <future>
#include <memory>
#include <optional>
#include <span>
#include <stop_token>
#include <string>
#include <string_view>
#include <wasmtime.hh>

#include "src/wasm/profile/profile.pb.h"
#include "src/wasm/wasm.pb.h"
#include "wasm/runtime/runtime.h"
#include "wasm/runtime/stack_samples.h"

namespace modlock::wasm {

// Limits bounds what one mod may consume. A mod that exceeds a limit traps,
// and only that mod stops; a slow event runs on and is reported.
struct Limits {
  // memory_bytes caps each linear memory the mod creates or grows.
  int64_t memory_bytes = int64_t{256} << 20;
  // start_budget bounds module initialization, which runs package setup,
  // and the Start event, where a script mod evaluates its whole script. Both
  // run while the server loads the mod, before players are in it.
  std::chrono::milliseconds start_budget{5000};
  // slow_event is the time past which an event is slow. Half a second still
  // fits one slow engine call such as adding a bot (about 270 ms). A slow
  // event finishes; the instance reports it. Commands and presses arrive
  // under the engine's CPU budget for a client's messages, a few hundred
  // milliseconds, so the libraries run their handlers with the next frame.
  std::chrono::milliseconds slow_event{500};
  // event_budget bounds one event, including the host calls it makes. It
  // stops only a runaway loop, which would otherwise hold the server for
  // good. Times count the engine thread's processor time, the interpreter's
  // garbage collection included: a stall in which the thread waits, such as
  // preemption or paging on a machine short of memory, spends none of it,
  // since stopping the mod would not end it.
  std::chrono::milliseconds event_budget{5000};
  // sample_after is the time a call may run before the instance samples
  // where it is: on every epoch tick from then on, about every 10 ms. A call
  // is due once both its processor time and its steady clock time pass it,
  // since Wine steps processor time by 10 ms and would otherwise make a call
  // that just began look due. A call that ends sooner is not sampled, and
  // pays at most two extra epoch callbacks. Zero never samples.
  std::chrono::milliseconds sample_after{0};
  // stop ends a running call within one epoch tick once a stop is
  // requested, as a spent budget does, for an instance that runs off the
  // engine thread and must stop when its owner does. An instance without a
  // stop source never checks it.
  std::stop_token stop;
};

// Instance runs one WebAssembly mod in its own Wasmtime store. The mod sees
// WASI preview 1 with standard output and error but no files, environment,
// arguments or network, and the two modlock imports: host_call, which hands
// the host a Call, and host_read, which copies the host's pending Call or
// Reply into mod memory. Deliver calls the mod's modlock_event export. A trap,
// an exhausted budget or a boundary violation fails the instance permanently;
// later deliveries return that failure.
//
// Methods are single-threaded (normally on the engine thread); the only other
// threads are the runtime epoch ticker and the background guest-sampler
// builder.
class Instance {
 public:
  // HostCall answers one call from the mod. It runs inside Deliver or Load on
  // the calling thread.
  using HostCall = std::function<Reply(const Call&)>;

  // Print takes what the mod wrote to standard output or, when error is
  // true, to standard error. It runs inside Deliver or Load on the calling
  // thread.
  using Print = std::function<void(bool error, std::string_view bytes)>;

  ~Instance();
  Instance(const Instance&) = delete;
  Instance& operator=(const Instance&) = delete;

  // Load compiles module in runtime, or reuses its compiled copy,
  // instantiates it and runs its _initialize export within
  // limits.start_budget. host_call answers the mod's calls for the instance
  // lifetime, starting during initialization. print takes the mod's standard
  // output and error, which are the process's own when it is empty. runtime
  // must outlive the instance.
  [[nodiscard]] static std::expected<std::unique_ptr<Instance>, std::string> Load(
      Runtime& runtime, std::span<const uint8_t> module, const Limits& limits, HostCall host_call,
      Print print = {});

  // Deliver hands call to the mod and returns its reply, within
  // limits.start_budget for the Start event and limits.event_budget for any
  // other. A nested delivery from inside a host call is refused without
  // failing the instance.
  [[nodiscard]] std::expected<Reply, std::string> Deliver(const Call& call);

  // Failure returns the reason the instance stopped, or nullopt while it runs.
  [[nodiscard]] const std::optional<std::string>& Failure() const { return failure_; }

  // MemoryBytes returns the size of the mod's linear memory, which only
  // grows. Call it from the thread that runs the instance.
  [[nodiscard]] uint64_t MemoryBytes() {
    return memory_ ? memory_->size(store_.context()) * 65536 : 0;
  }

  // Slow reports whether the last delivered event ran past
  // limits.slow_event.
  [[nodiscard]] bool Slow() const { return budget_.spent >= limits_.slow_event; }

  // ProcessorTime returns the processor time the last delivered event took.
  [[nodiscard]] std::chrono::nanoseconds ProcessorTime() const { return budget_.spent; }

  // Report describes where the last delivered event's processor time went,
  // such as "Frame took 12 ms, 9 ms of it in host calls, the slowest SetHero
  // at 8 ms".
  [[nodiscard]] std::string Report() const;

  // Describe returns the same as Report in a message, with the stacks sampled
  // while the event ran and the linear memory size. Skipped is left zero.
  [[nodiscard]] profile::SlowFrame Describe() const;

 private:
  Instance(Runtime& runtime, const Limits& limits, HostCall host_call, Print print);

  std::expected<void, std::string> Instantiate(std::span<const uint8_t> module);
  std::expected<void, std::string> DefineImports(wasmtime::Linker& linker);

  // DefinePoll replaces WASI's poll_oneoff, its one function that waits, with
  // PollImport. A wait would hold the engine thread outside the budget, which
  // counts processor time.
  static std::expected<void, std::string> DefinePoll(wasmtime::Linker& linker);

  // PollImport answers each subscription at once, as if its time had come or
  // its file were ready, and returns a WASI error number. Go reads the clock
  // again after a poll and polls until a timer is due, so its sleeps keep their
  // length and spend the budget. Go stops on an error, so a wait is answered
  // and not refused. A Python time.sleep returns at once.
  static uint32_t PollImport(wasmtime::Caller& caller, uint32_t subscriptions, uint32_t events,
                             uint32_t count, uint32_t result);

  // Initialize runs the initialization exports holds, which registers the
  // mod's handlers, and asks an interpreter where it reads a request for its
  // own stack.
  std::expected<void, std::string> Initialize(wasmtime::Instance& exports);
  wasmtime::Result<uint32_t, wasmtime::Trap> HostCallImport(wasmtime::Caller caller, uint32_t data,
                                                            uint32_t size);
  wasmtime::Result<std::monostate, wasmtime::Trap> HostReadImport(wasmtime::Caller caller,
                                                                  uint32_t data, uint32_t size);

  // Budget is the running call's processor time limit and how its host calls
  // spent it. began is the thread's processor time when the call started,
  // started the steady clock then, and spent is the time the call took once
  // it returned. host and
  // slowest_time are the host calls' steady clock time, which Wine measures
  // finer than processor time.
  struct Budget {
    std::string call;
    std::chrono::milliseconds limit{};
    std::chrono::nanoseconds began{};
    std::chrono::steady_clock::time_point started{};
    std::chrono::nanoseconds spent{};
    std::chrono::nanoseconds host{};
    std::string slowest;
    std::chrono::nanoseconds slowest_time{};
    uint64_t memory_bytes = 0;
  };

  // SetBudget starts the budget limit for call.
  void SetBudget(std::string call, std::chrono::milliseconds limit);
  // Left returns the processor time left in budget_, below zero once spent.
  std::chrono::nanoseconds Left() const;
  // Ran returns the time the running call has run by the lesser of its
  // processor time and its steady clock time, the time sample_after counts.
  std::chrono::nanoseconds Ran() const;
  // Ticks returns the epoch ticks that cover left, zero once it is spent.
  static uint64_t Ticks(std::chrono::nanoseconds left);
  // NextTicks returns the epoch ticks until the budget is spent or, once the
  // call is due samples, until the next sample.
  uint64_t NextTicks() const;
  // ArmDeadline sets the epoch deadline to NextTicks.
  void ArmDeadline();
  // Sample takes a sample of the running call if it has run past
  // limits_.sample_after. An interpreter module takes it itself, when it next
  // polls its flag; any other module's Wasm stack is recorded here.
  void Sample(wasmtime::Store::Context context);
  // FinishSamples ends the sampling of the call that returned, folding what
  // was sampled into samples_.
  void FinishSamples();
  // PrepareSampler starts building the guest sampler the next slow call
  // takes, on its own thread.
  void PrepareSampler();
  // Spent describes the returned call's time: spent in all, how much went to
  // host calls and the slowest of them.
  std::string Spent() const;
  // Stop fails the instance after a trap: an overrun budget, which it
  // describes with where the time went, or else the trap itself.
  std::string Stop(std::string trap);
  std::string Fail(std::string reason);

  // runtime_ compiles the module and advances the epoch the budgets count.
  Runtime& runtime_;
  // module_ keeps the compiled module shared while this instance lives.
  std::shared_ptr<const wasmtime::Module> module_;
  Limits limits_;
  HostCall host_call_;
  Print print_;
  // store_ owns the instance, its memory and its WASI state.
  wasmtime::Store store_;
  std::optional<wasmtime::Memory> memory_;
  std::optional<wasmtime::Func> event_;
  // An interpreter module samples itself: it exports modlock_sample_flag,
  // the address in its memory of a word that asks for a sample, and
  // modlock_samples, which returns the stacks it counted as a StackSamples.
  // sample_flag_ is that address, and samples_func_ the export.
  std::optional<uint32_t> sample_flag_;
  std::optional<wasmtime::Func> samples_func_;
  // sampled_ is true once the running call took a sample. guest_ records the
  // Wasm stacks of a module that does not sample itself, and last_sample_ is
  // the thread's processor time at its last sample. A guest sampler indexes
  // every function of the module, which takes milliseconds and a few
  // megabytes for a large one, so spare_ builds the next one off the engine
  // thread; a call due samples before it is ready skips those samples.
  bool sampled_ = false;
  std::unique_ptr<GuestSampler> guest_;
  std::future<std::unique_ptr<GuestSampler>> spare_;
  std::chrono::nanoseconds last_sample_{};
  // samples_ holds the stacks sampled during the last call that returned.
  profile::StackSamples samples_;
  // pending_ holds the encoded message host_read copies next.
  std::string pending_;
  Budget budget_;
  // busy_ is true while a call into the mod is running, the one that takes an
  // interpreter's samples included. It refuses a nested event, whose failure
  // would free the instance under the running call.
  bool busy_ = false;
  std::optional<std::string> failure_;
};

}  // namespace modlock::wasm
