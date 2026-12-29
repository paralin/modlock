#pragma once

#include <cstdint>

#include "modlock/export.h"

namespace modlock::gameinterop {

// Wire protocol constants shared byte-for-byte with PufferLib ocean/deadlock_fight.
inline constexpr uint32_t kDlRlMagic = 0x444C524Cu;  // "DLRL"
inline constexpr uint32_t kDlRlVersion = 2u;
inline constexpr int kDlRlMaxArenas = 6;
inline constexpr int kDlRlMaxAgents = 12;  // 2 * kDlRlMaxArenas
inline constexpr int kDlRlNumAgents = 2;   // default 1-arena count
inline constexpr int kDlRlObsDim = 128;
inline constexpr int kDlRlActHeads = 6;
inline constexpr int kDlRlActLogits = 42;  // [9, 9, 5, 5, 7, 7]

inline constexpr uint32_t kDlRlFlagReset = 1u << 0;
inline constexpr uint32_t kDlRlFlagQuit = 1u << 1;

#pragma pack(push, 1)
struct RlStepObs {
  uint32_t magic;
  uint32_t version;
  uint32_t flags;
  uint32_t tick;
  float sim_time;
  uint32_t num_arenas;
  uint32_t num_agents;
  uint32_t episode_step[kDlRlMaxArenas];
  uint32_t reset_count[kDlRlMaxArenas];
  uint8_t cross_arena_los;
  uint8_t pad[3];
  float rewards[kDlRlMaxAgents];
  uint8_t terminals[kDlRlMaxAgents];
  uint8_t los_visible[kDlRlMaxAgents];
  float hp[kDlRlMaxAgents];
  float max_hp[kDlRlMaxAgents];
  float stamina[kDlRlMaxAgents];
  float pos[kDlRlMaxAgents][3];
  float vel[kDlRlMaxAgents][3];
  float cooldown_rem[kDlRlMaxAgents][4];
  uint8_t action_mask[kDlRlMaxAgents][kDlRlActLogits];
  float obs[kDlRlMaxAgents][kDlRlObsDim];
};

struct RlStepAct {
  uint32_t magic;
  uint32_t version;
  uint32_t flags;
  uint32_t stride;
  uint8_t reset_arena[kDlRlMaxArenas];
  uint8_t swap_sides[kDlRlMaxArenas];
  uint8_t actions[kDlRlMaxAgents][kDlRlActHeads];
  uint8_t pad[4];
};
#pragma pack(pop)

static_assert(sizeof(RlStepAct) == 104, "RlStepAct wire size mismatch");

// Synchronous C++ RL step barrier invoked on the server thread inside
// GameFrameThunk when MODLOCK_RL_PORT or MODLOCK_RL_SHM is configured.
class MODLOCK_API RlBridge {
 public:
  // OnGameFrame runs once per engine tick after ISource2Server::GameFrame.
  // When RL bridge env vars are unset, this is a single relaxed atomic check.
  static void OnGameFrame(bool simulating);
};

}  // namespace modlock::gameinterop
