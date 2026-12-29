//go:build deps_only

#include "modlock/rl_actor_service.h"

#include <algorithm>
#include <chrono>
#include <cstdint>
#include <cstring>
#include <fstream>
#include <map>
#include <memory>
#include <mutex>
#include <optional>
#include <span>
#include <string>
#include <string_view>
#include <utility>
#include <variant>
#include <vector>
#include <wasmtime.hh>

#include "src/wasm/rl/actor.pb.h"

namespace modlock {
namespace {

using wasm::rl::ACTOR_STATUS_FAULT_CHECKSUM;
using wasm::rl::ACTOR_STATUS_FAULT_DEADLINE;
using wasm::rl::ACTOR_STATUS_FAULT_DEGENERATE_MASK;
using wasm::rl::ACTOR_STATUS_FAULT_DIM_MISMATCH;
using wasm::rl::ACTOR_STATUS_FAULT_INVALID_HANDLE;
using wasm::rl::ACTOR_STATUS_FAULT_INVALID_REQUEST;
using wasm::rl::ACTOR_STATUS_FAULT_LATCHED;
using wasm::rl::ACTOR_STATUS_FAULT_NON_FINITE;
using wasm::rl::ACTOR_STATUS_FAULT_SCHEMA_MISMATCH;
using wasm::rl::ACTOR_STATUS_FAULT_TRAP;
using wasm::rl::ACTOR_STATUS_OK;
using wasm::rl::ActorStatus;

constexpr size_t kPmgrFixedHeaderBytes = 64;

uint32_t ReadLeU32(const uint8_t* p) {
  return uint32_t{p[0]} | (uint32_t{p[1]} << 8) | (uint32_t{p[2]} << 16) | (uint32_t{p[3]} << 24);
}

ActorStatus MapGuestStatus(uint32_t code) {
  switch (code) {
    case 0:
      return ACTOR_STATUS_OK;
    case 1:
      return ACTOR_STATUS_FAULT_INVALID_HANDLE;
    case 2:
      return ACTOR_STATUS_FAULT_SCHEMA_MISMATCH;
    case 3:
      return ACTOR_STATUS_FAULT_CHECKSUM;
    case 4:
      return ACTOR_STATUS_FAULT_DIM_MISMATCH;
    case 5:
      return ACTOR_STATUS_FAULT_NON_FINITE;
    case 6:
      return ACTOR_STATUS_FAULT_LATCHED;
    case 7:
      return ACTOR_STATUS_FAULT_DEGENERATE_MASK;
    default:
      return ACTOR_STATUS_FAULT_TRAP;
  }
}

std::string DescribeGuestStatus(ActorStatus status) {
  switch (status) {
    case ACTOR_STATUS_OK:
      return {};
    case ACTOR_STATUS_FAULT_INVALID_HANDLE:
      return "invalid actor handle";
    case ACTOR_STATUS_FAULT_SCHEMA_MISMATCH:
      return "schema or PMGR header mismatch";
    case ACTOR_STATUS_FAULT_CHECKSUM:
      return "PMGR blob truncated or CRC-32 mismatch";
    case ACTOR_STATUS_FAULT_DIM_MISMATCH:
      return "tensor dimension or slot mismatch";
    case ACTOR_STATUS_FAULT_NON_FINITE:
      return "non-finite value detected in weights, observations, hidden state, or logits";
    case ACTOR_STATUS_FAULT_LATCHED:
      return "actor is latched in faulted state";
    case ACTOR_STATUS_FAULT_DEGENERATE_MASK:
      return "all actions masked out in a discrete head";
    case ACTOR_STATUS_FAULT_TRAP:
      return "WASM actor trapped";
    case ACTOR_STATUS_FAULT_DEADLINE:
      return "step call exceeded wall-clock safety deadline";
    case ACTOR_STATUS_FAULT_INVALID_REQUEST:
      return "invalid protobuf request";
    default:
      return "unknown actor fault";
  }
}

wasmtime::Engine CreateActorEngine() {
  wasmtime::Config config;
  config.wasm_simd(true);
  config.cranelift_opt_level(wasmtime::OptLevel::Speed);
  return wasmtime::Engine(std::move(config));
}

template <typename T>
std::optional<T> FindExport(wasmtime::Instance& instance, wasmtime::Store& store,
                            std::string_view name) {
  auto exported = instance.get(store.context(), name);
  auto* found = exported ? std::get_if<T>(&*exported) : nullptr;
  return found ? std::optional<T>(*found) : std::nullopt;
}

// ActorSandbox owns one isolated Wasmtime store, compiled instance, guest
// handle, and preallocated linear-memory staging buffers for a single model.
struct ActorSandbox {
  std::string owner_mod;
  wasmtime::Store store;
  std::optional<wasmtime::Instance> instance;
  std::optional<wasmtime::Memory> memory;

  std::optional<wasmtime::TypedFunc<uint32_t, uint32_t>> fn_alloc;
  std::optional<wasmtime::TypedFunc<uint32_t, std::monostate>> fn_free;
  std::optional<wasmtime::TypedFunc<std::tuple<uint32_t, uint32_t, uint32_t>, uint64_t>> fn_create;
  std::optional<wasmtime::TypedFunc<uint64_t, uint32_t>> fn_destroy;
  std::optional<wasmtime::TypedFunc<std::tuple<uint64_t, uint32_t>, uint32_t>> fn_reset_slot;
  std::optional<
      wasmtime::TypedFunc<std::tuple<uint64_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t,
                                     uint32_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t,
                                     uint32_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t>,
                          uint32_t>>
      fn_step_batch;

  uint64_t guest_handle = 0;
  uint32_t obs_dim = 0;
  uint32_t output_dim = 0;
  uint32_t num_heads = 0;

  // Preallocated guest linear-memory staging buffers (sized for kMaxSlots).
  uint32_t p_slots = 0;
  uint32_t p_resets = 0;
  uint32_t p_obs = 0;
  uint32_t p_mask = 0;
  uint32_t p_logits = 0;
  uint32_t p_actions = 0;

  uint32_t consecutive_deadline_overruns = 0;
  bool faulted = false;
  ActorStatus latched_status = ACTOR_STATUS_OK;
  std::string fault_reason;

  explicit ActorSandbox(wasmtime::Engine& engine, size_t max_memory_bytes) : store(engine) {
    store.limiter(static_cast<int64_t>(max_memory_bytes), 1024, 1, 4, 1);
  }

  void Latch(ActorStatus status, std::string reason) {
    if (!faulted) {
      faulted = true;
      latched_status = status;
      fault_reason = std::move(reason);
    }
  }

  uint8_t* MemData() { return memory->data(store.context()).data(); }

  size_t MemSize() { return memory->data(store.context()).size(); }

  std::expected<uint32_t, std::string> Alloc(uint32_t bytes) {
    auto res = fn_alloc->call(store.context(), bytes);
    if (!res) {
      return std::unexpected("mingru_alloc trapped: " + res.err().message());
    }
    const uint32_t ptr = res.ok();
    if (ptr == 0 || uint64_t{ptr} + bytes > MemSize()) {
      return std::unexpected("mingru_alloc returned out-of-bounds pointer");
    }
    return ptr;
  }

  void Free(uint32_t ptr) {
    if (ptr == 0 || !fn_free) {
      return;
    }
    (void)fn_free->call(store.context(), ptr);
  }

  void DestroyGuest() {
    if (guest_handle == 0 || !fn_destroy) {
      return;
    }
    (void)fn_destroy->call(store.context(), guest_handle);
    guest_handle = 0;
  }
};

template <typename Reply>
std::string SerializeFault(ActorStatus status, std::string_view reason) {
  Reply reply;
  reply.set_status(status);
  reply.set_fallback_to_scripted(true);
  reply.set_fault_reason(std::string(reason));
  return reply.SerializeAsString();
}

}  // namespace

struct RlActorService::Impl {
  Options options;
  wasmtime::Engine engine;
  wasmtime::Module module;

  mutable std::mutex mu;
  uint64_t next_handle = 1;
  std::map<uint64_t, std::unique_ptr<ActorSandbox>> actors;

  Impl(Options opts, wasmtime::Engine eng, wasmtime::Module mod)
      : options(opts), engine(std::move(eng)), module(std::move(mod)) {}

  ~Impl() {
    std::lock_guard lock(mu);
    for (auto& [_, sandbox] : actors) {
      sandbox->DestroyGuest();
    }
    actors.clear();
  }

  std::expected<std::unique_ptr<ActorSandbox>, std::string> InstantiateSandbox(
      std::string_view mod) {
    auto sandbox = std::make_unique<ActorSandbox>(engine, options.max_memory_bytes);
    sandbox->owner_mod = std::string(mod);

    // Zero WASI capabilities: only proc_exit is linked, and it traps cleanly
    // instead of exiting the host process.
    wasmtime::Linker linker(engine);
    auto proc_exit = linker.func_wrap(
        "wasi_snapshot_preview1", "proc_exit",
        [](int32_t code) -> wasmtime::Result<std::monostate, wasmtime::Trap> {
          return wasmtime::Trap("blood_mingru called proc_exit(" + std::to_string(code) + ")");
        });
    if (!proc_exit) {
      return std::unexpected("failed to link proc_exit: " + proc_exit.err().message());
    }

    auto inst = linker.instantiate(sandbox->store.context(), module);
    if (!inst) {
      return std::unexpected("failed to instantiate blood_mingru: " + inst.err().message());
    }
    sandbox->instance = std::move(inst.ok());

    auto mem = FindExport<wasmtime::Memory>(*sandbox->instance, sandbox->store, "memory");
    if (!mem) {
      return std::unexpected("blood_mingru missing exported memory");
    }
    sandbox->memory = std::move(*mem);

    if (auto ctors =
            FindExport<wasmtime::Func>(*sandbox->instance, sandbox->store, "__wasm_call_ctors")) {
      if (auto called = ctors->call(sandbox->store.context(), {}); !called) {
        return std::unexpected("__wasm_call_ctors trapped: " + called.err().message());
      }
    }

    auto bind_alloc =
        FindExport<wasmtime::Func>(*sandbox->instance, sandbox->store, "mingru_alloc");
    auto bind_free = FindExport<wasmtime::Func>(*sandbox->instance, sandbox->store, "mingru_free");
    auto bind_create =
        FindExport<wasmtime::Func>(*sandbox->instance, sandbox->store, "mingru_create");
    auto bind_destroy =
        FindExport<wasmtime::Func>(*sandbox->instance, sandbox->store, "mingru_destroy");
    auto bind_reset =
        FindExport<wasmtime::Func>(*sandbox->instance, sandbox->store, "mingru_reset_slot");
    auto bind_step =
        FindExport<wasmtime::Func>(*sandbox->instance, sandbox->store, "mingru_step_batch");
    if (!bind_alloc || !bind_free || !bind_create || !bind_destroy || !bind_reset || !bind_step) {
      return std::unexpected("blood_mingru missing required ABI exports");
    }

    auto t_alloc = bind_alloc->typed<uint32_t, uint32_t>(sandbox->store.context());
    auto t_free = bind_free->typed<uint32_t, std::monostate>(sandbox->store.context());
    auto t_create = bind_create->typed<std::tuple<uint32_t, uint32_t, uint32_t>, uint64_t>(
        sandbox->store.context());
    auto t_destroy = bind_destroy->typed<uint64_t, uint32_t>(sandbox->store.context());
    auto t_reset =
        bind_reset->typed<std::tuple<uint64_t, uint32_t>, uint32_t>(sandbox->store.context());
    auto t_step =
        bind_step->typed<std::tuple<uint64_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t,
                                    uint32_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t,
                                    uint32_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t>,
                         uint32_t>(sandbox->store.context());
    if (!t_alloc || !t_free || !t_create || !t_destroy || !t_reset || !t_step) {
      return std::unexpected("blood_mingru export signature mismatch");
    }

    sandbox->fn_alloc = std::move(t_alloc.ok());
    sandbox->fn_free = std::move(t_free.ok());
    sandbox->fn_create = std::move(t_create.ok());
    sandbox->fn_destroy = std::move(t_destroy.ok());
    sandbox->fn_reset_slot = std::move(t_reset.ok());
    sandbox->fn_step_batch = std::move(t_step.ok());
    return sandbox;
  }

  std::string HandleLoad(std::string_view mod, std::string_view payload) {
    wasm::rl::LoadActorRequest req;
    if (!req.ParseFromArray(payload.data(), static_cast<int>(payload.size()))) {
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_INVALID_REQUEST,
                                                      "failed to parse LoadActorRequest");
    }
    if (req.schema_version() != kSchemaVersion) {
      return SerializeFault<wasm::rl::LoadActorReply>(
          ACTOR_STATUS_FAULT_SCHEMA_MISMATCH,
          "unsupported schema_version: " + std::to_string(req.schema_version()));
    }
    const std::string& blob = req.model_blob();
    if (blob.empty()) {
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_CHECKSUM,
                                                      "empty model_blob");
    }

    std::lock_guard lock(mu);
    size_t owned = 0;
    for (const auto& [_, actor] : actors) {
      if (actor->owner_mod == mod) {
        ++owned;
      }
    }
    if (owned >= options.max_actors_per_mod) {
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_INVALID_REQUEST,
                                                      "mod exceeded max_actors_per_mod limit");
    }

    auto created = InstantiateSandbox(mod);
    if (!created) {
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_TRAP, created.error());
    }
    auto sandbox = std::move(*created);

    auto p_blob = sandbox->Alloc(static_cast<uint32_t>(blob.size()));
    auto p_status = sandbox->Alloc(4);
    if (!p_blob || !p_status) {
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_TRAP,
                                                      !p_blob ? p_blob.error() : p_status.error());
    }
    std::memcpy(sandbox->MemData() + *p_blob, blob.data(), blob.size());
    const uint32_t zero = 0;
    std::memcpy(sandbox->MemData() + *p_status, &zero, 4);

    auto res = sandbox->fn_create->call(
        sandbox->store.context(),
        std::make_tuple(*p_blob, static_cast<uint32_t>(blob.size()), *p_status));
    if (!res) {
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_TRAP, res.err().message());
    }
    uint32_t out_status = 0;
    std::memcpy(&out_status, sandbox->MemData() + *p_status, 4);
    sandbox->Free(*p_blob);
    sandbox->Free(*p_status);

    const uint64_t guest_handle = res.ok();
    if (out_status != 0 || guest_handle == 0) {
      const ActorStatus mapped =
          out_status != 0 ? MapGuestStatus(out_status) : ACTOR_STATUS_FAULT_SCHEMA_MISMATCH;
      return SerializeFault<wasm::rl::LoadActorReply>(mapped, DescribeGuestStatus(mapped));
    }

    if (blob.size() < kPmgrFixedHeaderBytes) {
      sandbox->DestroyGuest();
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_SCHEMA_MISMATCH,
                                                      "PMGR header smaller than 64 bytes");
    }
    const auto* header = reinterpret_cast<const uint8_t*>(blob.data());
    sandbox->guest_handle = guest_handle;
    sandbox->obs_dim = ReadLeU32(header + 12);
    sandbox->num_heads = ReadLeU32(header + 24);
    sandbox->output_dim = ReadLeU32(header + 28);

    // Preallocate staging buffers once for up to kMaxSlots bots so StepBatch
    // performs zero guest allocations on the hot path.
    auto p_slots = sandbox->Alloc(kMaxSlots * sizeof(uint32_t));
    auto p_resets = sandbox->Alloc(kMaxSlots);
    auto p_obs = sandbox->Alloc(kMaxSlots * sandbox->obs_dim * sizeof(float));
    auto p_mask = sandbox->Alloc(kMaxSlots * sandbox->output_dim);
    auto p_logits = sandbox->Alloc(kMaxSlots * sandbox->output_dim * sizeof(float));
    auto p_actions = sandbox->Alloc(kMaxSlots * sandbox->num_heads * sizeof(uint32_t));
    if (!p_slots || !p_resets || !p_obs || !p_mask || !p_logits || !p_actions) {
      sandbox->DestroyGuest();
      return SerializeFault<wasm::rl::LoadActorReply>(ACTOR_STATUS_FAULT_TRAP,
                                                      "failed to preallocate staging buffers");
    }
    sandbox->p_slots = *p_slots;
    sandbox->p_resets = *p_resets;
    sandbox->p_obs = *p_obs;
    sandbox->p_mask = *p_mask;
    sandbox->p_logits = *p_logits;
    sandbox->p_actions = *p_actions;

    const uint64_t host_handle = next_handle++;
    actors.emplace(host_handle, std::move(sandbox));

    wasm::rl::LoadActorReply reply;
    reply.set_status(ACTOR_STATUS_OK);
    reply.set_handle(host_handle);
    reply.set_fallback_to_scripted(false);
    return reply.SerializeAsString();
  }

  std::string HandleStepBatch(std::string_view mod, std::string_view payload) {
    wasm::rl::StepBatchRequest req;
    if (!req.ParseFromArray(payload.data(), static_cast<int>(payload.size()))) {
      return SerializeFault<wasm::rl::StepBatchReply>(ACTOR_STATUS_FAULT_INVALID_REQUEST,
                                                      "failed to parse StepBatchRequest");
    }

    std::lock_guard lock(mu);
    auto it = actors.find(req.handle());
    if (it == actors.end() || it->second->owner_mod != mod) {
      return SerializeFault<wasm::rl::StepBatchReply>(ACTOR_STATUS_FAULT_INVALID_HANDLE,
                                                      "unknown or unauthorized actor handle");
    }
    ActorSandbox& sandbox = *it->second;
    if (sandbox.faulted) {
      return SerializeFault<wasm::rl::StepBatchReply>(ACTOR_STATUS_FAULT_LATCHED,
                                                      sandbox.fault_reason);
    }

    if (req.schema_version() != kSchemaVersion) {
      sandbox.Latch(ACTOR_STATUS_FAULT_SCHEMA_MISMATCH,
                    "unsupported step schema_version: " + std::to_string(req.schema_version()));
      return SerializeFault<wasm::rl::StepBatchReply>(sandbox.latched_status, sandbox.fault_reason);
    }

    const uint32_t batch_size = static_cast<uint32_t>(req.slots_size());
    if (batch_size == 0 || batch_size > kMaxSlots) {
      sandbox.Latch(ACTOR_STATUS_FAULT_DIM_MISMATCH,
                    "batch_size out of range 1..16: " + std::to_string(batch_size));
      return SerializeFault<wasm::rl::StepBatchReply>(sandbox.latched_status, sandbox.fault_reason);
    }
    if (req.obs_dim() != sandbox.obs_dim || req.output_dim() != sandbox.output_dim ||
        req.num_heads() != sandbox.num_heads) {
      sandbox.Latch(ACTOR_STATUS_FAULT_DIM_MISMATCH,
                    "request dimensions do not match loaded model");
      return SerializeFault<wasm::rl::StepBatchReply>(sandbox.latched_status, sandbox.fault_reason);
    }
    const size_t expected_obs = static_cast<size_t>(batch_size) * sandbox.obs_dim;
    const size_t expected_mask = static_cast<size_t>(batch_size) * sandbox.output_dim;
    if (req.reset_flags().size() != batch_size ||
        static_cast<size_t>(req.obs_size()) != expected_obs ||
        (!req.action_mask().empty() && req.action_mask().size() != expected_mask)) {
      sandbox.Latch(ACTOR_STATUS_FAULT_DIM_MISMATCH, "request payload lengths do not match batch");
      return SerializeFault<wasm::rl::StepBatchReply>(sandbox.latched_status, sandbox.fault_reason);
    }

    // Copy inputs into preallocated guest linear-memory staging buffers.
    uint8_t* mem = sandbox.MemData();
    std::memcpy(mem + sandbox.p_slots, req.slots().data(), batch_size * sizeof(uint32_t));
    std::memcpy(mem + sandbox.p_resets, req.reset_flags().data(), batch_size);
    std::memcpy(mem + sandbox.p_obs, req.obs().data(), expected_obs * sizeof(float));
    if (req.action_mask().empty()) {
      std::memset(mem + sandbox.p_mask, 1, expected_mask);
    } else {
      std::memcpy(mem + sandbox.p_mask, req.action_mask().data(), expected_mask);
    }

    const auto started = std::chrono::steady_clock::now();
    auto res = sandbox.fn_step_batch->call(
        sandbox.store.context(),
        std::make_tuple(sandbox.guest_handle, req.schema_version(), batch_size, sandbox.obs_dim,
                        sandbox.output_dim, sandbox.num_heads, sandbox.p_slots, batch_size,
                        sandbox.p_resets, batch_size, sandbox.p_obs,
                        static_cast<uint32_t>(expected_obs), sandbox.p_mask,
                        static_cast<uint32_t>(expected_mask), sandbox.p_logits,
                        static_cast<uint32_t>(expected_mask), sandbox.p_actions,
                        static_cast<uint32_t>(batch_size * sandbox.num_heads)));
    const auto elapsed = std::chrono::duration_cast<std::chrono::microseconds>(
        std::chrono::steady_clock::now() - started);

    if (!res) {
      sandbox.Latch(ACTOR_STATUS_FAULT_TRAP, res.err().message());
      return SerializeFault<wasm::rl::StepBatchReply>(ACTOR_STATUS_FAULT_TRAP,
                                                      sandbox.fault_reason);
    }
    if (options.hard_step_deadline > std::chrono::microseconds::zero() &&
        elapsed > options.hard_step_deadline) {
      sandbox.Latch(ACTOR_STATUS_FAULT_DEADLINE,
                    "step took " + std::to_string(elapsed.count()) + "us > hard deadline " +
                        std::to_string(options.hard_step_deadline.count()) + "us");
      return SerializeFault<wasm::rl::StepBatchReply>(ACTOR_STATUS_FAULT_DEADLINE,
                                                      sandbox.fault_reason);
    }
    if (elapsed > options.step_deadline) {
      ++sandbox.consecutive_deadline_overruns;
      const uint32_t limit = std::max<uint32_t>(1u, options.consecutive_deadline_limit);
      if (sandbox.consecutive_deadline_overruns >= limit) {
        sandbox.Latch(ACTOR_STATUS_FAULT_DEADLINE,
                      "step exceeded soft deadline " +
                          std::to_string(options.step_deadline.count()) + "us for " +
                          std::to_string(sandbox.consecutive_deadline_overruns) +
                          " consecutive calls (last=" + std::to_string(elapsed.count()) + "us)");
        return SerializeFault<wasm::rl::StepBatchReply>(ACTOR_STATUS_FAULT_DEADLINE,
                                                        sandbox.fault_reason);
      }
    } else {
      sandbox.consecutive_deadline_overruns = 0;
    }

    const uint32_t rc = res.ok();
    if (rc != 0) {
      const ActorStatus st = MapGuestStatus(rc);
      sandbox.Latch(st, DescribeGuestStatus(st));
      return SerializeFault<wasm::rl::StepBatchReply>(st, sandbox.fault_reason);
    }

    mem = sandbox.MemData();
    wasm::rl::StepBatchReply reply;
    reply.set_status(ACTOR_STATUS_OK);
    reply.set_fallback_to_scripted(false);

    const size_t num_actions = static_cast<size_t>(batch_size) * sandbox.num_heads;
    auto* actions = reply.mutable_actions();
    actions->Resize(static_cast<int>(num_actions), 0);
    std::memcpy(actions->mutable_data(), mem + sandbox.p_actions, num_actions * sizeof(uint32_t));

    if (req.return_logits()) {
      auto* logits = reply.mutable_logits();
      logits->Resize(static_cast<int>(expected_mask), 0.0f);
      std::memcpy(logits->mutable_data(), mem + sandbox.p_logits, expected_mask * sizeof(float));
    }
    return reply.SerializeAsString();
  }

  std::string HandleResetSlot(std::string_view mod, std::string_view payload) {
    wasm::rl::ResetSlotRequest req;
    if (!req.ParseFromArray(payload.data(), static_cast<int>(payload.size()))) {
      return SerializeFault<wasm::rl::ResetSlotReply>(ACTOR_STATUS_FAULT_INVALID_REQUEST,
                                                      "failed to parse ResetSlotRequest");
    }

    std::lock_guard lock(mu);
    auto it = actors.find(req.handle());
    if (it == actors.end() || it->second->owner_mod != mod) {
      return SerializeFault<wasm::rl::ResetSlotReply>(ACTOR_STATUS_FAULT_INVALID_HANDLE,
                                                      "unknown or unauthorized actor handle");
    }
    ActorSandbox& sandbox = *it->second;
    if (sandbox.faulted) {
      return SerializeFault<wasm::rl::ResetSlotReply>(ACTOR_STATUS_FAULT_LATCHED,
                                                      sandbox.fault_reason);
    }

    auto res = sandbox.fn_reset_slot->call(sandbox.store.context(),
                                           std::make_tuple(sandbox.guest_handle, req.slot()));
    if (!res) {
      sandbox.Latch(ACTOR_STATUS_FAULT_TRAP, res.err().message());
      return SerializeFault<wasm::rl::ResetSlotReply>(ACTOR_STATUS_FAULT_TRAP,
                                                      sandbox.fault_reason);
    }
    const uint32_t rc = res.ok();
    if (rc != 0) {
      const ActorStatus st = MapGuestStatus(rc);
      sandbox.Latch(st, DescribeGuestStatus(st));
      return SerializeFault<wasm::rl::ResetSlotReply>(st, sandbox.fault_reason);
    }

    wasm::rl::ResetSlotReply reply;
    reply.set_status(ACTOR_STATUS_OK);
    reply.set_fallback_to_scripted(false);
    return reply.SerializeAsString();
  }

  std::string HandleDestroy(std::string_view mod, std::string_view payload) {
    wasm::rl::DestroyActorRequest req;
    if (!req.ParseFromArray(payload.data(), static_cast<int>(payload.size()))) {
      return SerializeFault<wasm::rl::DestroyActorReply>(ACTOR_STATUS_FAULT_INVALID_REQUEST,
                                                         "failed to parse DestroyActorRequest");
    }

    std::lock_guard lock(mu);
    auto it = actors.find(req.handle());
    if (it == actors.end() || it->second->owner_mod != mod) {
      return SerializeFault<wasm::rl::DestroyActorReply>(ACTOR_STATUS_FAULT_INVALID_HANDLE,
                                                         "unknown or unauthorized actor handle");
    }
    it->second->DestroyGuest();
    actors.erase(it);

    wasm::rl::DestroyActorReply reply;
    reply.set_status(ACTOR_STATUS_OK);
    reply.set_fallback_to_scripted(false);
    return reply.SerializeAsString();
  }

  void DestroyForMod(std::string_view mod) {
    std::lock_guard lock(mu);
    for (auto it = actors.begin(); it != actors.end();) {
      if (it->second->owner_mod == mod) {
        it->second->DestroyGuest();
        it = actors.erase(it);
      } else {
        ++it;
      }
    }
  }
};

RlActorService::RlActorService(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

RlActorService::~RlActorService() = default;

std::expected<std::unique_ptr<RlActorService>, std::string> RlActorService::FromBytes(
    std::span<const uint8_t> wasm_bytes) {
  return FromBytes(wasm_bytes, Options{});
}

std::expected<std::unique_ptr<RlActorService>, std::string> RlActorService::FromBytes(
    std::span<const uint8_t> wasm_bytes, Options options) {
  if (wasm_bytes.empty()) {
    return std::unexpected("blood_mingru wasm_bytes is empty");
  }
  wasmtime::Engine engine = CreateActorEngine();
  auto compiled = wasmtime::Module::compile(
      engine, wasmtime::Span<uint8_t>(const_cast<uint8_t*>(wasm_bytes.data()), wasm_bytes.size()));
  if (!compiled) {
    return std::unexpected("failed to compile blood_mingru.wasm: " + compiled.err().message());
  }
  auto impl = std::make_unique<Impl>(options, std::move(engine), std::move(compiled.ok()));
  return std::unique_ptr<RlActorService>(new RlActorService(std::move(impl)));
}

std::expected<std::unique_ptr<RlActorService>, std::string> RlActorService::FromFile(
    const std::filesystem::path& wasm_path) {
  return FromFile(wasm_path, Options{});
}

std::expected<std::unique_ptr<RlActorService>, std::string> RlActorService::FromFile(
    const std::filesystem::path& wasm_path, Options options) {
  std::ifstream file(wasm_path, std::ios::binary | std::ios::ate);
  if (!file) {
    return std::unexpected("failed to open " + wasm_path.string());
  }
  const auto size = file.tellg();
  if (size <= 0) {
    return std::unexpected("empty wasm file: " + wasm_path.string());
  }
  std::vector<uint8_t> bytes(static_cast<size_t>(size));
  file.seekg(0);
  if (!file.read(reinterpret_cast<char*>(bytes.data()), size)) {
    return std::unexpected("failed to read " + wasm_path.string());
  }
  return FromBytes(bytes, options);
}

void RlActorService::Attach(WasmHost& host) {
  host.Provide(std::string(kServiceName),
               [this](std::string_view mod, std::string_view method, std::string_view payload) {
                 return Handle(mod, method, payload);
               });
  host.Observe(this);
}

void RlActorService::Detach(WasmHost& host) {
  host.Provide(std::string(kServiceName), nullptr);
  host.Unobserve(this);
}

std::expected<std::string, std::string> RlActorService::Handle(std::string_view mod,
                                                               std::string_view method,
                                                               std::string_view payload) {
  if (method == "Load" || method == "LoadActor") {
    return impl_->HandleLoad(mod, payload);
  }
  if (method == "StepBatch") {
    return impl_->HandleStepBatch(mod, payload);
  }
  if (method == "ResetSlot") {
    return impl_->HandleResetSlot(mod, payload);
  }
  if (method == "Destroy" || method == "DestroyActor") {
    return impl_->HandleDestroy(mod, payload);
  }
  return std::unexpected("unknown deadlock.rl_actor method: " + std::string(method));
}

size_t RlActorService::ActiveActors() const {
  std::lock_guard lock(impl_->mu);
  return impl_->actors.size();
}

size_t RlActorService::ActiveActorsForMod(std::string_view mod) const {
  std::lock_guard lock(impl_->mu);
  size_t count = 0;
  for (const auto& [_, actor] : impl_->actors) {
    if (actor->owner_mod == mod) {
      ++count;
    }
  }
  return count;
}

bool RlActorService::IsFaulted(uint64_t handle) const {
  std::lock_guard lock(impl_->mu);
  auto it = impl_->actors.find(handle);
  return it != impl_->actors.end() && it->second->faulted;
}

void RlActorService::Started(std::string_view, const std::filesystem::path&, bool) {}

void RlActorService::Logged(std::string_view, std::string_view) {}

void RlActorService::Failed(std::string_view, std::string_view) {}

void RlActorService::Ui(std::string_view, int32_t, const wasm::ui::Change&) {}

void RlActorService::Halted(std::string_view mod) {
  impl_->DestroyForMod(mod);
}

}  // namespace modlock
