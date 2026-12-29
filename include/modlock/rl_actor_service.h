#pragma once

#include <chrono>
#include <cstddef>
#include <cstdint>
#include <expected>
#include <filesystem>
#include <memory>
#include <span>
#include <string>
#include <string_view>

#include "modlock/export.h"
#include "modlock/wasm_host.h"

namespace modlock {

// RlActorService provides the synchronous "deadlock.rl_actor" CallService
// extension backed by a sandboxed Wasmtime instance of blood_mingru.wasm.
//
// Each loaded actor owns an isolated Wasmtime store with zero WASI filesystem,
// network, clock, or environment capabilities and preallocated linear-memory
// staging buffers so StepBatch performs zero guest allocations on the hot path.
//
// Any descriptor mismatch, corrupt PMGR blob, NaN/Inf, degenerate mask, WASM
// trap, or sustained/hard wall-clock deadline overrun permanently latches that
// actor into FAULTED state and returns fallback_to_scripted = true so mods fall
// back to the scripted Fighter behavior tree for the remainder of the match.
//
// Observing WasmHost via Attach ensures Halted(mod) immediately destroys all
// actors owned by that mod and reclaims their Wasmtime stores.
class MODLOCK_API RlActorService final : public WasmHostObserver {
 public:
  static constexpr std::string_view kServiceName = "deadlock.rl_actor";
  static constexpr uint32_t kSchemaVersion = 1;
  static constexpr uint32_t kMaxSlots = 16;

  struct Options {
    // Soft per-call wall-clock deadline inside Modlock's 4 ms kFrameBudget.
    // A single overrun below hard_step_deadline is tolerated so an isolated OS
    // scheduler preemption blip does not latch an active actor; reaching
    // consecutive_deadline_limit consecutive overruns latches FAULT_DEADLINE.
    std::chrono::microseconds step_deadline{2000};
    // Hard per-call wall-clock safety fuse. Any single call exceeding this
    // latches FAULT_DEADLINE immediately to guard against genuinely stuck
    // actors, while tolerating rare single-shot OS/Wine scheduler preemption
    // spikes above 3.5 ms (sustained > 2 ms overruns still latch via
    // step_deadline and consecutive_deadline_limit). Set to 0 to disable the
    // hard cap and rely only on step_deadline and consecutive_deadline_limit.
    std::chrono::microseconds hard_step_deadline{6000};
    // Number of consecutive step_deadline overruns required to latch
    // FAULT_DEADLINE (reset to 0 on the next call within step_deadline).
    uint32_t consecutive_deadline_limit = 3;
    // Per-actor Wasmtime linear memory cap.
    size_t max_memory_bytes = 64 * 1024 * 1024;
    // Maximum live actors a single mod may hold concurrently.
    uint32_t max_actors_per_mod = 8;
  };

  // FromBytes compiles blood_mingru.wasm bytes once into a shared Wasmtime
  // engine and module.
  [[nodiscard]] static std::expected<std::unique_ptr<RlActorService>, std::string> FromBytes(
      std::span<const uint8_t> wasm_bytes, Options options);
  [[nodiscard]] static std::expected<std::unique_ptr<RlActorService>, std::string> FromBytes(
      std::span<const uint8_t> wasm_bytes);

  // FromFile reads and compiles blood_mingru.wasm from disk.
  [[nodiscard]] static std::expected<std::unique_ptr<RlActorService>, std::string> FromFile(
      const std::filesystem::path& wasm_path, Options options);
  [[nodiscard]] static std::expected<std::unique_ptr<RlActorService>, std::string> FromFile(
      const std::filesystem::path& wasm_path);

  ~RlActorService() override;
  RlActorService(const RlActorService&) = delete;
  RlActorService& operator=(const RlActorService&) = delete;

  // Attach registers "deadlock.rl_actor" on host and observes mod halts.
  // This service must outlive the attachment or Detach before destruction.
  void Attach(WasmHost& host);

  // Detach withdraws "deadlock.rl_actor" and stops observing host.
  void Detach(WasmHost& host);

  // Handle dispatches one synchronous CallService invocation for mod.
  [[nodiscard]] std::expected<std::string, std::string> Handle(std::string_view mod,
                                                               std::string_view method,
                                                               std::string_view payload);

  // ActiveActors returns the number of currently loaded actors across all mods.
  [[nodiscard]] size_t ActiveActors() const;

  // ActiveActorsForMod returns the number of currently loaded actors owned by mod.
  [[nodiscard]] size_t ActiveActorsForMod(std::string_view mod) const;

  // IsFaulted reports whether handle refers to an active actor latched in FAULTED state.
  [[nodiscard]] bool IsFaulted(uint64_t handle) const;

  // WasmHostObserver overrides.
  void Started(std::string_view mod, const std::filesystem::path& path, bool reloaded) override;
  void Logged(std::string_view mod, std::string_view text) override;
  void Failed(std::string_view mod, std::string_view error) override;
  void Ui(std::string_view mod, int32_t slot, const wasm::ui::Change& change) override;
  void Halted(std::string_view mod) override;

 private:
  struct Impl;
  explicit RlActorService(std::unique_ptr<Impl> impl);

  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock
