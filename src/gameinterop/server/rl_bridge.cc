#include "modlock/gameinterop/rl_bridge.h"

#include <algorithm>
#include <array>
#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <iostream>
#include <memory>
#include <optional>
#include <string>
#include <thread>
#include <vector>

#include "modlock/gameinterop/command_hook.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/engine_server.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/native_trace.h"
#include "modlock/gameinterop/pawn_functions.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/transmit_hook.h"
#include "modlock/gameinterop/turbo_mode.h"

#if defined(_WIN32)
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#endif

namespace modlock::gameinterop {
namespace {

constexpr float kPi = 3.14159265358979323846f;
constexpr float kDegToRad = kPi / 180.0f;
constexpr float kRadToDeg = 180.0f / kPi;

// Deadlock engine button bits (matching js/src/bits.ts).
constexpr uint64_t kBtnAttack = uint64_t{1} << 0;
constexpr uint64_t kBtnCrouch = uint64_t{1} << 2;
constexpr uint64_t kBtnAltFire = uint64_t{1} << 11;
constexpr uint64_t kBtnReload = uint64_t{1} << 13;
constexpr uint64_t kBtnMelee = uint64_t{1} << 32;
constexpr uint64_t kBtnAbility1 = uint64_t{1} << 33;
constexpr uint64_t kBtnAbility2 = uint64_t{1} << 34;
constexpr uint64_t kBtnAbility3 = uint64_t{1} << 35;
constexpr uint64_t kBtnUltimate = uint64_t{1} << 36;
constexpr uint64_t kBtnParry = uint64_t{1} << 42;
constexpr uint64_t kBtnDash = uint64_t{1} << 44;
constexpr uint64_t kBtnJump = uint64_t{1} << 48;

// 6 spatially isolated map sectors, each with 3 fight-block start pairs
// (primary, train variant, and held-out variant). Every pair of sectors is
// separated by >= 2,400 units and/or solid geometry so arenas never see or
// shoot each other (cross_los = 0).
constexpr int kStartsPerArena = 3;
constexpr std::array<std::array<std::array<std::array<float, 3>, 2>, kStartsPerArena>,
                     kDlRlMaxArenas>
    kArenaStarts = {{
        // Sector 0: East outer street, North (x > 7400, y > 1000)
        {{
            {{{7415.0f, 1649.0f, 270.0f}, {7802.0f, 1723.0f, 265.0f}}},
            {{{8037.0f, 1049.0f, 263.0f}, {8108.0f, 1345.0f, 258.0f}}},
            {{{8046.0f, 2510.0f, 259.0f}, {7822.0f, 2384.0f, 265.0f}}},
        }},
        // Sector 1: West outer street, South (x < -7400, y < -200)
        {{
            {{{-7415.0f, -1649.0f, 270.0f}, {-7802.0f, -1723.0f, 265.0f}}},
            {{{-7800.0f, -1147.0f, 258.0f}, {-8050.0f, -777.0f, 161.0f}}},
            {{{-7896.0f, -699.0f, 138.0f}, {-7751.0f, -247.0f, 138.0f}}},
        }},
        // Sector 2: West inner lane (x in [-5900, -4600])
        {{
            {{{-4900.0f, -1150.0f, 265.0f}, {-4900.0f, -750.0f, 265.0f}}},
            {{{-4624.0f, 1442.0f, 266.0f}, {-4626.0f, 1857.0f, 266.0f}}},
            {{{-5666.0f, 1150.0f, 266.0f}, {-5914.0f, 1283.0f, 266.0f}}},
        }},
        // Sector 3: East inner lane (x in [4300, 5900], y > 700)
        {{
            {{{4900.0f, 1150.0f, 265.0f}, {4900.0f, 750.0f, 265.0f}}},
            {{{5891.0f, 775.0f, 266.0f}, {5636.0f, 738.0f, 266.0f}}},
            {{{4777.0f, 1673.0f, 266.0f}, {4383.0f, 2233.0f, 281.0f}}},
        }},
        // Sector 4: Mid lane, South (x in [-1400, 0], y < -2000)
        {{
            {{{0.0f, -2400.0f, 265.0f}, {0.0f, -2000.0f, 265.0f}}},
            {{{-499.0f, -2849.0f, 386.0f}, {-1151.0f, -3276.0f, 386.0f}}},
            {{{-1328.0f, -3443.0f, 386.0f}, {-560.0f, -3393.0f, 386.0f}}},
        }},
        // Sector 5: Mid lane, North (x in [-1000, 1500], y > 300)
        {{
            {{{0.0f, 2400.0f, 265.0f}, {0.0f, 2000.0f, 265.0f}}},
            {{{-746.0f, 602.0f, 394.0f}, {-930.0f, 367.0f, 383.0f}}},
            {{{1083.0f, 407.0f, 394.0f}, {1395.0f, 830.0f, 394.0f}}},
        }},
    }};

// 3-lane packed spawns (MODLOCK_RL_LANE_MODE=1):
//   a % 3 == 0: Yellow (gameLane=1, west outer, x ~ -7600)
//   a % 3 == 1: Blue   (gameLane=4, mid,        x ~ 0)
//   a % 3 == 2: Green  (gameLane=6, east outer, x ~ +7600)
// For K=3 (3x 1v1, 6 heroes): pairs 0,1,2 occupy Yellow, Blue, Green.
// For K=6 (3x 2v2, 12 heroes): pairs (0,3) in Yellow, (1,4) in Blue, (2,5) in Green.
constexpr std::array<std::array<std::array<float, 3>, 2>, kDlRlMaxArenas> kLaneStarts = {{
    {{{-7415.0f, -1649.0f, 270.0f}, {-7802.0f, -1723.0f, 265.0f}}},  // 0: Yellow (gameLane=1) pair A
    {{{-499.0f, -2849.0f, 386.0f}, {-1151.0f, -3276.0f, 386.0f}}},   // 1: Blue   (gameLane=4) pair A
    {{{7415.0f, 1649.0f, 270.0f}, {7802.0f, 1723.0f, 265.0f}}},      // 2: Green  (gameLane=6) pair A
    {{{-7896.0f, -699.0f, 138.0f}, {-7751.0f, -247.0f, 138.0f}}},    // 3: Yellow (gameLane=1) pair B (2v2)
    {{{-746.0f, 602.0f, 394.0f}, {-930.0f, 367.0f, 383.0f}}},        // 4: Blue   (gameLane=4) pair B (2v2)
    {{{8037.0f, 1049.0f, 263.0f}, {8108.0f, 1345.0f, 258.0f}}},      // 5: Green  (gameLane=6) pair B (2v2)
}};

// Deadlock hero IDs for the 4-hero combat roster.
constexpr uint32_t kHeroInferno = 1u;  // Infernus (mobility / DoT)
constexpr uint32_t kHeroGhost = 4u;    // Lady Geist (ground AOE / drain)
constexpr uint32_t kHeroAtlas = 6u;    // Abrams (heavy melee / tank)
constexpr uint32_t kHeroHaze = 13u;    // Haze (gun / stealth)

int HeroClassIndex(uint32_t hero_id) {
  switch (hero_id) {
    case kHeroHaze:
      return 0;
    case kHeroAtlas:
      return 1;
    case kHeroGhost:
      return 2;
    case kHeroInferno:
      return 3;
    default:
      return -1;
  }
}

constexpr uint32_t kDefaultMaxEpisodeTicks = 960;  // 15.0 s at 64 Hz

// Shared memory layout (16 KiB page-aligned).
struct RlShmLayout {
  std::atomic<uint32_t> seq;  // even = server owns, odd = client owns
  uint32_t pad[3];
  RlStepObs obs;
  RlStepAct act;
};
static_assert(sizeof(RlShmLayout) <= 16384, "RlShmLayout must fit in 16 KiB");

float WrapDeg(float deg) {
  while (deg > 180.0f) deg -= 360.0f;
  while (deg < -180.0f) deg += 360.0f;
  return deg;
}

float ClampF(float v, float lo, float hi) {
  return std::max(lo, std::min(hi, v));
}

std::array<float, 3> AngleTo(const std::array<float, 3>& from, const std::array<float, 3>& to) {
  const float dx = to[0] - from[0];
  const float dy = to[1] - from[1];
  const float dz = to[2] - from[2];
  const float horiz = std::hypot(dx, dy);
  const float yaw = std::atan2(dy, dx) * kRadToDeg;
  const float pitch = -std::atan2(dz, std::max(horiz, 1e-3f)) * kRadToDeg;
  return {ClampF(pitch, -80.0f, 80.0f), WrapDeg(yaw), 0.0f};
}

// 9-way discrete axis values for forward/strafe heads.
constexpr float kAxis9[9] = {-1.0f, -0.75f, -0.5f, -0.25f, 0.0f, 0.25f, 0.5f, 0.75f, 1.0f};

// 12 horizontal ray angles (degrees relative to agent yaw) + 2 cover/pitch rays.
constexpr float kRayYawOffsets[12] = {0.0f,   15.0f,  -15.0f, 35.0f,  -35.0f, 65.0f,
                                      -65.0f, 95.0f,  -95.0f, 130.0f, -130.0f, 180.0f};
constexpr float kRayMaxDist = 1500.0f;

class RlBridgeImpl {
 public:
  bool InitFromEnv() {
    if (IsTurboMode()) {
      if (auto r = TransmitHook::EnsureTurboBypass(); !r) {
        std::cerr << "[modlock-rl] EnsureTurboBypass deferred: " << r.error() << '\n';
      } else {
        transmit_bypass_installed_ = true;
      }
    }
    const char* port_env = std::getenv("MODLOCK_RL_PORT");
    const char* shm_env = std::getenv("MODLOCK_RL_SHM");
    const char* stride_env = std::getenv("MODLOCK_RL_STRIDE");
    const char* max_ticks_env = std::getenv("MODLOCK_RL_MAX_TICKS");
    const char* rays_env = std::getenv("MODLOCK_RL_RAYS");
    const char* arenas_env = std::getenv("MODLOCK_RL_ARENAS");
    const char* shaping_env = std::getenv("MODLOCK_RL_SHAPING");
    const char* lane_mode_env = std::getenv("MODLOCK_RL_LANE_MODE");
    if (lane_mode_env != nullptr && std::strcmp(lane_mode_env, "1") == 0) {
      lane_mode_ = true;
    }

    if (stride_env != nullptr) {
      int s = std::atoi(stride_env);
      if (s >= 1 && s <= 64) stride_ = static_cast<uint32_t>(s);
    }
    if (max_ticks_env != nullptr) {
      int m = std::atoi(max_ticks_env);
      if (m >= 16 && m <= 64000) max_episode_ticks_ = static_cast<uint32_t>(m);
    }
    if (rays_env != nullptr && std::strcmp(rays_env, "0") == 0) {
      enable_rays_ = false;
    }
    if (arenas_env != nullptr) {
      int k = std::atoi(arenas_env);
      if (k >= 1 && k <= kDlRlMaxArenas) {
        num_arenas_ = k;
        num_agents_ = 2 * k;
      }
    }
    if (shaping_env != nullptr &&
        (std::strcmp(shaping_env, "1") == 0 || std::strcmp(shaping_env, "OUTCOME") == 0 ||
         std::strcmp(shaping_env, "outcome") == 0)) {
      shaping_outcome_only_ = true;
    }

    if (shm_env != nullptr && shm_env[0] != '\0') {
      shm_path_ = shm_env;
      use_shm_ = true;
      enabled_ = true;
      return true;
    }
    if (port_env != nullptr && port_env[0] != '\0') {
      port_ = std::atoi(port_env);
      if (port_ > 0 && port_ < 65536) {
        use_shm_ = false;
        enabled_ = true;
        return true;
      }
    }
    return false;
  }

  bool Enabled() const { return enabled_; }

  void OnGameFrame(bool simulating) {
    if (!enabled_ || !simulating) {
      return;
    }
    ++total_frames_;

    // Lazy-init engine helpers once the world is live.
    if (!engine_ready_) {
      if (!TryInitEngineHelpers()) {
        return;
      }
    }

    if (IsTurboMode() && !transmit_bypass_installed_) {
      if (auto r = TransmitHook::EnsureTurboBypass()) {
        transmit_bypass_installed_ = true;
      }
    }

    // Discover 2 * num_arenas_ live hero bot slots (wait until hero_haze finishes loading).
    if (!slots_ready_) {
      if (!DiscoverBotSlots()) {
        return;
      }
    }

    // Connect IPC transport once bots are live.
    if (!ipc_connected_) {
      if (!ConnectIpc()) {
        return;
      }
    }

    // Handle any per-arena 1-tick in-place resets cleanly on the reset tick.
    bool any_reset = false;
    for (int a = 0; a < num_arenas_; ++a) {
      if (arena_reset_pending_[a]) {
        PerformInPlaceResetArena(a);
        arena_reset_pending_[a] = false;
        any_reset = true;
      }
    }
    if (global_reset_pending_) {
      global_reset_pending_ = false;
      ticks_since_step_ = stride_;  // Immediately emit post-reset obs on next check.
      return;
    }
    if (any_reset && num_arenas_ == 1) {
      ticks_since_step_ = stride_;
      return;
    }

    ++ticks_since_step_;
    if (ticks_since_step_ < stride_) {
      return;
    }
    ticks_since_step_ = 0;

    StepBarrier();
  }

 private:
  bool TryInitEngineHelpers() {
#if defined(_WIN32)
    auto image = MappedModuleImage::ForModule(L"server.dll");
    if (!image) {
      return false;
    }
    if (!server_) {
      if (auto srv = EngineServer::Resolve()) {
        server_.emplace(std::move(*srv));
      }
    }
    if (!trace_) {
      if (auto tr = NativeTrace::Install(*image)) {
        trace_.emplace(std::move(*tr));
      }
    }
    if (!motion_) {
      if (auto m = ResolvePawnMotion(*image)) {
        motion_ = *m;
      }
    }
    if (!observer_) {
      observer_.emplace(PawnObserver::LiveSeams(/*movement_enabled=*/true), true);
      observer_->Prepare();
    }
    CommandHook::SetOverrideDecide(
        [this](int32_t slot) -> std::optional<CommandHook::Command> { return DecideForSlot(slot); });
    if (!CommandHook::IsInstalled() && !command_hook_) {
      auto hook = CommandHook::Install(
          *image, [](int32_t) -> std::optional<CommandHook::Command> { return std::nullopt; },
          [](int32_t, uint64_t, uint64_t) -> uint64_t { return 0; });
      if (hook) {
        command_hook_.emplace(std::move(*hook));
      } else {
        std::cerr << "[modlock-rl] CommandHook unavailable: " << hook.error() << '\n';
        return false;
      }
    }
    engine_ready_ = observer_.has_value() && (CommandHook::IsInstalled() || command_hook_.has_value());
    return engine_ready_;
#else
    return false;
#endif
  }

  bool DiscoverBotSlots() {
    if (!observer_ || total_frames_ < 320) return false;
    std::vector<int32_t> team2;
    std::vector<int32_t> team3;
    std::vector<int32_t> other;
    for (int32_t s = 0; s < kMaxPlayerSlots; ++s) {
      const auto st = ConnectionTracker::StateForSlot(s);
      if (!st.occupied || !st.is_bot) continue;
      auto sample = observer_->Observe(s);
      if (!sample || sample->pawn == nullptr || sample->health <= 0) continue;
      const int32_t mhp = sample->effective_max_health.value_or(sample->max_health);
      if (mhp <= 200) continue;  // wait until real hero pawn replaces 100-HP placeholder
      if (sample->team == 2) {
        team2.push_back(s);
      } else if (sample->team == 3) {
        team3.push_back(s);
      } else {
        other.push_back(s);
      }
    }
    if (static_cast<int>(team2.size()) >= num_arenas_ &&
        static_cast<int>(team3.size()) >= num_arenas_) {
      for (int a = 0; a < num_arenas_; ++a) {
        bot_slots_[2 * a] = team2[a];
        bot_slots_[2 * a + 1] = team3[a];
      }
    } else if (static_cast<int>(team2.size() + team3.size() + other.size()) >= num_agents_) {
      // Fallback: sequential slot order.
      int found = 0;
      for (int32_t s = 0; s < kMaxPlayerSlots && found < num_agents_; ++s) {
        const auto st = ConnectionTracker::StateForSlot(s);
        if (!st.occupied || !st.is_bot) continue;
        auto sample = observer_->Observe(s);
        if (!sample || sample->pawn == nullptr || sample->health <= 0) continue;
        const int32_t mhp = sample->effective_max_health.value_or(sample->max_health);
        if (mhp <= 200) continue;
        bot_slots_[found++] = s;
      }
      if (found < num_agents_) return false;
    } else {
      return false;
    }

    slots_ready_ = true;
    for (int a = 0; a < num_arenas_; ++a) {
      PerformInPlaceResetArena(a);
      arena_reset_count_[a] = 0;
    }
    ticks_since_step_ = stride_;  // Emit initial post-reset observation immediately.
    std::cout << "[modlock-rl] bound arenas=" << num_arenas_ << " agents=" << num_agents_
              << " slots=(";
    for (int i = 0; i < num_agents_; ++i) {
      if (i > 0) std::cout << ",";
      std::cout << bot_slots_[i];
    }
    std::cout << ") stride=" << stride_ << " turbo=" << (IsTurboMode() ? 1 : 0)
              << " lane_mode=" << (lane_mode_ ? 1 : 0)
              << " shaping=" << (shaping_outcome_only_ ? "OUTCOME" : "DELTA")
              << " transmit_hook=" << (transmit_bypass_installed_ ? 1 : 0)
              << " transport=" << (use_shm_ ? "shm" : "tcp") << std::endl;
    return true;
  }

  bool ConnectIpc() {
#if defined(_WIN32)
    if (use_shm_) {
      HANDLE file = ::CreateFileA(shm_path_.c_str(), GENERIC_READ | GENERIC_WRITE,
                                  FILE_SHARE_READ | FILE_SHARE_WRITE, nullptr, OPEN_ALWAYS,
                                  FILE_ATTRIBUTE_NORMAL, nullptr);
      if (file == INVALID_HANDLE_VALUE) {
        std::cerr << "[modlock-rl] CreateFileA failed for " << shm_path_ << " err="
                  << ::GetLastError() << '\n';
        return false;
      }
      HANDLE mapping = ::CreateFileMappingA(file, nullptr, PAGE_READWRITE, 0, 16384, nullptr);
      ::CloseHandle(file);
      if (mapping == nullptr) {
        std::cerr << "[modlock-rl] CreateFileMappingA failed err=" << ::GetLastError() << '\n';
        return false;
      }
      void* view = ::MapViewOfFile(mapping, FILE_MAP_ALL_ACCESS, 0, 0, 16384);
      ::CloseHandle(mapping);
      if (view == nullptr) {
        std::cerr << "[modlock-rl] MapViewOfFile failed err=" << ::GetLastError() << '\n';
        return false;
      }
      shm_ = reinterpret_cast<RlShmLayout*>(view);
      shm_->seq.store(0, std::memory_order_release);
      ipc_connected_ = true;
      std::cout << "[modlock-rl] SHM ready at " << shm_path_ << std::endl;
      return true;
    }

    // TCP loopback server (accepts 1 PufferLib client).
    WSADATA wsa{};
    ::WSAStartup(MAKEWORD(2, 2), &wsa);
    SOCKET listen_sock = ::socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (listen_sock == INVALID_SOCKET) {
      return false;
    }
    int opt = 1;
    ::setsockopt(listen_sock, SOL_SOCKET, SO_REUSEADDR, reinterpret_cast<const char*>(&opt),
                 sizeof(opt));
    sockaddr_in addr{};
    addr.sin_family = AF_INET;
    addr.sin_addr.s_addr = ::htonl(INADDR_LOOPBACK);
    addr.sin_port = ::htons(static_cast<uint16_t>(port_));
    if (::bind(listen_sock, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) != 0 ||
        ::listen(listen_sock, 1) != 0) {
      std::cerr << "[modlock-rl] TCP bind/listen failed on port " << port_ << " err="
                << ::WSAGetLastError() << '\n';
      ::closesocket(listen_sock);
      return false;
    }
    std::cout << "[modlock-rl] TCP_LISTENING port=" << port_ << std::endl;
    SOCKET client = ::accept(listen_sock, nullptr, nullptr);
    ::closesocket(listen_sock);
    if (client == INVALID_SOCKET) {
      return false;
    }
    int nodelay = 1;
    ::setsockopt(client, IPPROTO_TCP, TCP_NODELAY, reinterpret_cast<const char*>(&nodelay),
                 sizeof(nodelay));
    client_sock_ = client;
    ipc_connected_ = true;
    std::cout << "[modlock-rl] TCP_CONNECTED port=" << port_ << std::endl;
    return true;
#else
    return false;
#endif
  }

  bool SendAll(const void* data, size_t len) {
#if defined(_WIN32)
    const auto* p = static_cast<const char*>(data);
    size_t sent = 0;
    while (sent < len) {
      int n = ::send(client_sock_, p + sent, static_cast<int>(len - sent), 0);
      if (n <= 0) return false;
      sent += static_cast<size_t>(n);
    }
    return true;
#else
    (void)data;
    (void)len;
    return false;
#endif
  }

  bool RecvAll(void* data, size_t len) {
#if defined(_WIN32)
    auto* p = static_cast<char*>(data);
    size_t got = 0;
    while (got < len) {
      int n = ::recv(client_sock_, p + got, static_cast<int>(len - got), 0);
      if (n <= 0) return false;
      got += static_cast<size_t>(n);
    }
    return true;
#else
    (void)data;
    (void)len;
    return false;
#endif
  }

  bool ExchangeIpc(const RlStepObs& obs, RlStepAct& act) {
    const auto t0 = std::chrono::steady_clock::now();
    bool ok = false;
    if (use_shm_) {
      std::memcpy(&shm_->obs, &obs, sizeof(obs));
      uint32_t cur = shm_->seq.load(std::memory_order_relaxed);
      uint32_t next_odd = cur + 1;
      shm_->seq.store(next_odd, std::memory_order_release);
      uint32_t spin = 0;
      while (shm_->seq.load(std::memory_order_acquire) == next_odd) {
        if (++spin > 4000) {
          std::this_thread::yield();
        }
      }
      std::memcpy(&act, &shm_->act, sizeof(act));
      ok = (act.magic == kDlRlMagic);
    } else {
      ok = SendAll(&obs, sizeof(obs)) && RecvAll(&act, sizeof(act)) && (act.magic == kDlRlMagic);
    }
    const auto t1 = std::chrono::steady_clock::now();
    ipc_us_sum_ +=
        static_cast<double>(std::chrono::duration_cast<std::chrono::nanoseconds>(t1 - t0).count()) *
        1e-3;
    ++ipc_count_;
    return ok;
  }

  // Static-geometry TraceOptions (never leaks dynamic/hidden entities).
  static TraceOptions StaticWorldTraceOptions() {
    TraceOptions opts;
    opts.interacts_with = TraceMask(TraceLayer::kSolid) | TraceMask(TraceLayer::kWorldGeometry) |
                          TraceMask(TraceLayer::kStaticLevel);
    opts.object_set = 0x01;  // static world geometry only
    opts.collision_group = 3;
    opts.iterate_entities = false;
    return opts;
  }

  bool HasStaticLos(const std::array<float, 3>& eye_a, const std::array<float, 3>& eye_b) const {
    if (!trace_ || !trace_->IsReady()) return true;
    auto res = trace_->Query(eye_a, eye_b, TraceLine{}, StaticWorldTraceOptions());
    if (!res) return true;
    return !res->DidHit() || res->fraction >= 0.98f;
  }

  void StepBarrier() {
    uint32_t eng_tick = total_frames_;
    float sim_time = static_cast<float>(total_frames_) / 64.0f;
    if (server_) {
      if (auto clk = server_->ReadClock()) {
        eng_tick = static_cast<uint32_t>(clk->tick);
        sim_time = clk->current_time;
      }
    }

    std::array<std::optional<PawnObserver::Sample>, kDlRlMaxAgents> samples;
    std::array<std::array<float, 3>, kDlRlMaxAgents> eyes{};
    std::array<bool, kDlRlMaxArenas> snapped_fountain{};
    for (int i = 0; i < num_agents_; ++i) {
      samples[i] = observer_->Observe(bot_slots_[i]);
    }
    // In lane_mode_, if Source 2 killed and respawned a hero in the base fountain
    // between decision ticks, snap that arena back in-place before emitting obs
    // (preserving terminals=1 for this step) so cross-lane drift stays 0.
    if (lane_mode_) {
      for (int a = 0; a < num_arenas_; ++a) {
        const auto& sp = kLaneStarts[a][0];
        bool drifted = false;
        for (int side = 0; side < 2; ++side) {
          const auto& s = samples[2 * a + side];
          if (!s || s->health <= 0 ||
              std::fabs(static_cast<float>(s->x) - sp[0]) > 1600.0f || s->z < -200.0) {
            drifted = true;
          }
        }
        if (drifted) {
          PerformInPlaceResetArena(a);
          snapped_fountain[a] = true;
          samples[2 * a] = observer_->Observe(bot_slots_[2 * a]);
          samples[2 * a + 1] = observer_->Observe(bot_slots_[2 * a + 1]);
        }
      }
    }
    for (int i = 0; i < num_agents_; ++i) {
      if (samples[i]) {
        if (samples[i]->eye_position) {
          eyes[i] = *samples[i]->eye_position;
        } else {
          eyes[i] = {static_cast<float>(samples[i]->x), static_cast<float>(samples[i]->y),
                     static_cast<float>(samples[i]->z + 64.0)};
        }
      }
    }

    RlStepObs out{};
    out.magic = kDlRlMagic;
    out.version = kDlRlVersion;
    out.flags = 0;
    out.tick = eng_tick;
    out.sim_time = sim_time;
    out.num_arenas = static_cast<uint32_t>(num_arenas_);
    out.num_agents = static_cast<uint32_t>(num_agents_);

    // Periodic cross-arena isolation check (every 32 steps when num_arenas_ > 1).
    uint8_t cross_los = 0;
    if (num_arenas_ > 1 && (ipc_count_ % 32 == 0)) {
      for (int a = 0; a < num_arenas_ && !cross_los; ++a) {
        for (int b = a + 1; b < num_arenas_ && !cross_los; ++b) {
          if (lane_mode_ && (a % 3) == (b % 3)) continue;  // same lane in 2v2
          if (samples[2 * a] && samples[2 * b] && HasStaticLos(eyes[2 * a], eyes[2 * b])) {
            cross_los = 1;
          }
        }
      }
    }
    out.cross_arena_los = cross_los;

    const TraceOptions static_opts = StaticWorldTraceOptions();

    for (int a = 0; a < num_arenas_; ++a) {
      out.episode_step[a] = arena_episode_step_[a];
      out.reset_count[a] = arena_reset_count_[a];

      const int i0 = 2 * a;
      const int i1 = 2 * a + 1;
      const bool los = (samples[i0] && samples[i1]) ? HasStaticLos(eyes[i0], eyes[i1]) : false;
      const bool episode_timeout = (arena_episode_ticks_[a] >= max_episode_ticks_);

      for (int side = 0; side < 2; ++side) {
        const int i = 2 * a + side;
        const int opp = 2 * a + (1 - side);
        const auto& me = samples[i];
        const auto& them = samples[opp];

        float hp = me ? static_cast<float>(me->health) : 0.0f;
        float max_hp =
            me ? static_cast<float>(std::max(1, me->effective_max_health.value_or(me->max_health)))
               : 650.0f;
        float stam = (me && me->stamina) ? me->stamina->current : 3.0f;
        float stam_max = (me && me->stamina) ? std::max(1.0f, me->stamina->max) : 3.0f;

        out.hp[i] = hp;
        out.max_hp[i] = max_hp;
        out.stamina[i] = stam;
        out.los_visible[i] = los ? 1 : 0;

        if (me) {
          out.pos[i][0] = static_cast<float>(me->x);
          out.pos[i][1] = static_cast<float>(me->y);
          out.pos[i][2] = static_cast<float>(me->z);
          if (me->movement && me->movement->abs_velocity) {
            out.vel[i][0] = (*me->movement->abs_velocity)[0];
            out.vel[i][1] = (*me->movement->abs_velocity)[1];
            out.vel[i][2] = (*me->movement->abs_velocity)[2];
          }
        }

        float opp_hp = them ? static_cast<float>(them->health) : 0.0f;
        float opp_max_hp =
            them ? static_cast<float>(std::max(1, them->effective_max_health.value_or(them->max_health)))
                 : 650.0f;
        // Trigger lethal terminal before Source 2's death/base-spawn-room teleport triggers.
        // In 6/8-tick lane_mode_ (especially 2v2 with trooper fire), use a wider margin.
        const float lethal_hp = lane_mode_ ? std::max(150.0f, 0.22f * max_hp)
                                           : std::max(60.0f, 0.09f * max_hp);
        const float opp_lethal_hp = lane_mode_ ? std::max(150.0f, 0.22f * opp_max_hp)
                                               : std::max(60.0f, 0.09f * opp_max_hp);
        bool dead = (hp <= lethal_hp);
        bool opp_dead = (opp_hp <= opp_lethal_hp);
        // Guard against any engine respawn-to-base or out-of-bounds drop.
        const auto& sp = lane_mode_ ? kLaneStarts[a][0] : kArenaStarts[a][arena_start_idx_[a]][0];
        const float dist_from_arena =
            me ? std::hypot(static_cast<float>(me->x) - sp[0], static_cast<float>(me->y) - sp[1])
               : 0.0f;
        const bool out_of_arena =
            snapped_fountain[a] || (dist_from_arena > 1800.0f) || (me && me->z < -250.0);
        bool term = (dead || opp_dead || episode_timeout || out_of_arena);
        float rew = 0.0f;
        if (shaping_outcome_only_) {
          if (term) {
            if (opp_dead && !dead) {
              rew = 1.0f;
            } else if (dead && !opp_dead) {
              rew = -1.0f;
            } else {
              rew = ClampF((hp - opp_hp) / std::max(1.0f, max_hp), -1.0f, 1.0f);
            }
          }
        } else {
          float dmg_dealt = std::max(0.0f, last_hp_[opp] - opp_hp);
          float dmg_taken = std::max(0.0f, last_hp_[i] - hp);
          rew = (dmg_dealt - dmg_taken) / std::max(1.0f, max_hp);
          if (opp_dead && !dead) rew += 1.0f;
          if (dead && !opp_dead) rew -= 1.0f;
        }
        out.rewards[i] = rew;
        out.terminals[i] = term ? 1 : 0;

        // Read ability cooldowns for action_mask + parity telemetry.
        bool ab_ready[4] = {true, true, true, true};
        if (auto abs = observer_->CurrentAbilitiesForSlot(bot_slots_[i])) {
          for (const auto& ab : *abs) {
            if (ab.slot < 4) {
              float rem = std::max(0.0f, ab.cooldown_end - sim_time);
              out.cooldown_rem[i][ab.slot] = rem;
              ab_ready[ab.slot] = (rem <= 0.01f);
            }
          }
        }

        // Build lawful 128-float observation vector.
        float* o = out.obs[i];
        int k = 0;
        o[k++] = hp / max_hp;
        o[k++] = stam / stam_max;
        o[k++] = me ? std::cos(me->eye_angles[1] * kDegToRad) : 1.0f;
        o[k++] = me ? std::sin(me->eye_angles[1] * kDegToRad) : 0.0f;
        o[k++] = me ? ClampF(me->eye_angles[0] / 80.0f, -1.0f, 1.0f) : 0.0f;
        o[k++] = out.vel[i][0] / 600.0f;
        o[k++] = out.vel[i][1] / 600.0f;
        o[k++] = out.vel[i][2] / 600.0f;
        o[k++] = (me && me->movement && me->movement->grounded_by_handle.value_or(true)) ? 1.0f : 0.0f;
        o[k++] = (me && me->movement && me->movement->dashing) ? 1.0f : 0.0f;
        o[k++] = (me && me->movement && me->movement->sliding) ? 1.0f : 0.0f;
        o[k++] = static_cast<float>(arena_episode_ticks_[a]) / static_cast<float>(max_episode_ticks_);
        for (int ab = 0; ab < 4; ++ab) {
          o[k++] = ClampF(out.cooldown_rem[i][ab] / 30.0f, 0.0f, 1.0f);
        }

        // Lawful fogged opponent features: ONLY populated when static LOS holds!
        if (los && me && them) {
          last_seen_age_[i] = 0;
          const float dx = static_cast<float>(them->x - me->x);
          const float dy = static_cast<float>(them->y - me->y);
          const float dz = static_cast<float>(them->z - me->z);
          const float dist = std::max(1.0f, std::hypot(dx, dy));
          const auto ang = AngleTo(eyes[i], eyes[opp]);
          const float dyaw = WrapDeg(ang[1] - me->eye_angles[1]) / 180.0f;
          const float dpitch = ClampF((ang[0] - me->eye_angles[0]) / 80.0f, -1.0f, 1.0f);
          o[k++] = 1.0f;  // visible
          o[k++] = 0.0f;  // age
          o[k++] = ClampF(dx / 1500.0f, -1.0f, 1.0f);
          o[k++] = ClampF(dy / 1500.0f, -1.0f, 1.0f);
          o[k++] = ClampF(dz / 500.0f, -1.0f, 1.0f);
          o[k++] = ClampF(dist / 1500.0f, 0.0f, 1.0f);
          o[k++] = dyaw;
          o[k++] = dpitch;
          o[k++] = opp_hp / std::max(1.0f, max_hp);
          if (them->movement && them->movement->abs_velocity) {
            o[k++] = (*them->movement->abs_velocity)[0] / 600.0f;
            o[k++] = (*them->movement->abs_velocity)[1] / 600.0f;
            o[k++] = (*them->movement->abs_velocity)[2] / 600.0f;
          } else {
            k += 3;
          }
          last_visible_target_[i] = eyes[opp];
          has_visible_target_[i] = true;
        } else {
          ++last_seen_age_[i];
          o[k++] = 0.0f;  // not visible
          o[k++] = ClampF(static_cast<float>(last_seen_age_[i]) / 64.0f, 0.0f, 1.0f);
          k += 10;  // strictly zeroed — zero hidden-world leaks!
          has_visible_target_[i] = false;
        }

        // Static-geometry NativeTrace ray fan (12 horizontal + 2 cover rays).
        if (enable_rays_ && me && trace_ && trace_->IsReady()) {
          const float base_yaw = me->eye_angles[1];
          for (int r = 0; r < 12; ++r) {
            const float rad = (base_yaw + kRayYawOffsets[r]) * kDegToRad;
            const TraceVector end = {eyes[i][0] + std::cos(rad) * kRayMaxDist,
                                     eyes[i][1] + std::sin(rad) * kRayMaxDist, eyes[i][2]};
            auto tr = trace_->Query(eyes[i], end, TraceLine{}, static_opts);
            o[k++] = tr ? tr->fraction : 1.0f;
          }
          const float fwd_rad = base_yaw * kDegToRad;
          const TraceVector low_start = {eyes[i][0], eyes[i][1], eyes[i][2] - 28.0f};
          const TraceVector low_end = {low_start[0] + std::cos(fwd_rad) * kRayMaxDist,
                                       low_start[1] + std::sin(fwd_rad) * kRayMaxDist, low_start[2]};
          auto tr_low = trace_->Query(low_start, low_end, TraceLine{}, static_opts);
          o[k++] = tr_low ? tr_low->fraction : 1.0f;

          const TraceVector up_end = {eyes[i][0] + std::cos(fwd_rad) * 600.0f,
                                      eyes[i][1] + std::sin(fwd_rad) * 600.0f, eyes[i][2] + 300.0f};
          auto tr_up = trace_->Query(eyes[i], up_end, TraceLine{}, static_opts);
          o[k++] = tr_up ? tr_up->fraction : 1.0f;
        } else {
          for (int r = 0; r < 14; ++r) o[k++] = 1.0f;
        }

        // Append-only 4-hero & kit features in obs[42..55] (public draft identity,
        // zero hidden spatial info; obs[18:28] stays strictly 0 when los == 0).
        const uint32_t my_hid = me ? me->hero_id : 0u;
        const uint32_t opp_hid = them ? them->hero_id : 0u;
        const int my_cls = HeroClassIndex(my_hid);
        const int opp_cls = HeroClassIndex(opp_hid);
        for (int c = 0; c < 4; ++c) o[k++] = (my_cls == c) ? 1.0f : 0.0f;    // [42..45] self hero
        for (int c = 0; c < 4; ++c) o[k++] = (opp_cls == c) ? 1.0f : 0.0f;   // [46..49] opp hero
        o[k++] = ClampF(max_hp / 1000.0f, 0.0f, 2.0f);                       // [50] self max_hp
        o[k++] = (my_hid == kHeroAtlas) ? 1.0f : 0.0f;                       // [51] self melee/tank
        o[k++] = (my_hid == kHeroGhost) ? 1.0f : 0.0f;                       // [52] self ground-AOE
        o[k++] = (my_hid == kHeroInferno) ? 1.0f : 0.0f;                     // [53] self mobility/DoT
        o[k++] = (opp_hid == kHeroAtlas) ? 1.0f : 0.0f;                      // [54] opp melee/tank
        o[k++] = static_cast<float>(arena_start_idx_[a]) / 2.0f;             // [55] start variant

        // Append-only lawful parry-ready & visible enemy heavy-melee windup cues in obs[56..59].
        // obs[56..57] are own parry cooldown state; obs[58..59] are strictly 0.0f whenever static LOS fails!
        o[k++] = (parry_cd_steps_[i] == 0) ? 1.0f : 0.0f;                    // [56] self parry ready
        o[k++] = ClampF(static_cast<float>(parry_cd_steps_[i]) / 80.0f, 0.0f, 1.0f);  // [57] self parry cd
        if (los && me && them) {
          o[k++] = ClampF(static_cast<float>(melee_hold_steps_[opp]) / 6.0f, 0.0f, 1.0f);  // [58] vis opp melee windup
          o[k++] = (melee_hold_steps_[opp] >= 2) ? 1.0f : 0.0f;                            // [59] vis opp heavy melee commit
        } else {
          o[k++] = 0.0f;  // strictly zeroed when occluded — zero hidden-world leak!
          o[k++] = 0.0f;
        }

        // Fill action_mask[42] for the 6 discrete heads: [9, 9, 5, 5, 7, 7].
        uint8_t* m = out.action_mask[i];
        std::memset(m, 1, kDlRlActLogits);
        if (stam < 1.0f) {
          m[18 + 3] = 0;  // dash
          m[18 + 4] = 0;  // dash_jump
        }
        if (parry_cd_steps_[i] > 0) {
          m[28 + 2] = 0;  // parry on cooldown
        }
        for (int ab = 0; ab < 4; ++ab) {
          if (!ab_ready[ab]) m[28 + 3 + ab] = 0;
        }
        if (!has_visible_target_[i]) {
          m[35 + 3] = 0;  // track_visible requires lawful LOS
          m[35 + 6] = 0;  // lead_visible requires lawful LOS
        }
      }
    }

    for (int i = 0; i < num_agents_; ++i) {
      last_hp_[i] = out.hp[i];
    }

    // Synchronous barrier: send obs and block until PufferLib returns actions!
    RlStepAct act{};
    if (!ExchangeIpc(out, act)) {
      std::cout << "[modlock-rl] IPC closed after steps=" << ipc_count_
                << " mean_ipc_us=" << (ipc_count_ > 0 ? ipc_us_sum_ / ipc_count_ : 0.0)
                << " transmit_skips=" << TransmitHook::ShortCircuitedCount() << std::endl;
      std::exit(0);
    }

    if ((act.flags & kDlRlFlagQuit) != 0) {
      std::cout << "[modlock-rl] QUIT steps=" << ipc_count_
                << " mean_ipc_us=" << (ipc_count_ > 0 ? ipc_us_sum_ / ipc_count_ : 0.0)
                << " transmit_skips=" << TransmitHook::ShortCircuitedCount() << std::endl;
      std::exit(0);
    }

    if (act.stride >= 1 && act.stride <= 64) {
      stride_ = act.stride;
    }

    const bool global_reset = (act.flags & kDlRlFlagReset) != 0;
    if (global_reset) {
      global_reset_pending_ = true;
    }

    for (int a = 0; a < num_arenas_; ++a) {
      ++arena_episode_step_[a];
      arena_episode_ticks_[a] += stride_;
      swap_sides_[a] = (act.swap_sides[a] != 0);

      const int i0 = 2 * a;
      const int i1 = 2 * a + 1;
      const uint8_t req_reset = act.reset_arena[a];
      const bool need_reset = global_reset || (req_reset != 0) ||
                              (out.terminals[i0] != 0) || (out.terminals[i1] != 0);
      if (need_reset) {
        if (req_reset >= 2) {
          // Explicit start variant selection: 2 -> variant 0, 3 -> variant 1, 4 -> variant 2 (held-out).
          arena_start_idx_[a] = (req_reset - 2) % kStartsPerArena;
        } else {
          // Rotate across training starts (variants 0 and 1), keeping variant 2 held out unless requested.
          arena_start_idx_[a] = (arena_reset_count_[a] + 1) % 2;
        }
        active_cmd_[i0] = CommandHook::Command{};
        active_cmd_[i1] = CommandHook::Command{};
        arena_reset_pending_[a] = true;
      } else {
        DecodeActionToCommand(i0, act.actions[i0], eyes[i0], samples[i0]);
        DecodeActionToCommand(i1, act.actions[i1], eyes[i1], samples[i1]);
        UpdateMeleeParryState(a, i0, i1, samples[i0], samples[i1]);
      }
    }
  }

  void DecodeActionToCommand(int i, const uint8_t heads[kDlRlActHeads],
                             const std::array<float, 3>& my_eye,
                             const std::optional<PawnObserver::Sample>& me) {
    CommandHook::Command cmd{};
    const int h_fwd = std::min<int>(heads[0], 8);
    const int h_str = std::min<int>(heads[1], 8);
    const int h_vert = std::min<int>(heads[2], 4);
    const int h_weap = std::min<int>(heads[3], 4);
    const int h_ab = std::min<int>(heads[4], 6);
    const int h_aim = std::min<int>(heads[5], 6);

    cmd.forward = kAxis9[h_fwd];
    cmd.left = kAxis9[h_str];

    uint64_t held = 0;
    uint64_t pressed = 0;
    if (h_vert == 1) {
      held |= kBtnJump;
      pressed |= kBtnJump;
    } else if (h_vert == 2) {
      held |= kBtnCrouch;
    } else if (h_vert == 3) {
      held |= kBtnDash;
      pressed |= kBtnDash;
    } else if (h_vert == 4) {
      held |= (kBtnDash | kBtnJump);
      pressed |= (kBtnDash | kBtnJump);
    }

    if (h_weap == 1) {
      held |= kBtnAttack;
    } else if (h_weap == 2) {
      held |= kBtnAltFire;
    } else if (h_weap == 3) {
      held |= kBtnReload;
      pressed |= kBtnReload;
    } else if (h_weap == 4) {
      held |= (kBtnAttack | kBtnAltFire);
    }

    if (h_ab == 1) {
      held |= kBtnMelee;
      pressed |= kBtnMelee;
    } else if (h_ab == 2) {
      held |= kBtnParry;
      pressed |= kBtnParry;
    } else if (h_ab == 3) {
      held |= kBtnAbility1;
      pressed |= kBtnAbility1;
    } else if (h_ab == 4) {
      held |= kBtnAbility2;
      pressed |= kBtnAbility2;
    } else if (h_ab == 5) {
      held |= kBtnAbility3;
      pressed |= kBtnAbility3;
    } else if (h_ab == 6) {
      held |= kBtnUltimate;
      pressed |= kBtnUltimate;
    }

    // Zero-cheat clamped Aim Proposal over current facing (max 24 deg per decision).
    float cur_yaw = me ? me->eye_angles[1] : last_yaw_[i];
    float cur_pitch = me ? me->eye_angles[0] : last_pitch_[i];
    float target_yaw = cur_yaw;
    float target_pitch = cur_pitch;

    constexpr float kMaxYawStep = 24.0f;
    constexpr float kMaxPitchStep = 14.0f;

    if (h_aim == 1) {
      target_yaw = WrapDeg(cur_yaw - 18.0f);
    } else if (h_aim == 2) {
      target_yaw = WrapDeg(cur_yaw - 6.0f);
    } else if (h_aim == 4) {
      target_yaw = WrapDeg(cur_yaw + 6.0f);
    } else if (h_aim == 5) {
      target_yaw = WrapDeg(cur_yaw + 18.0f);
    } else if ((h_aim == 3 || h_aim == 6) && has_visible_target_[i]) {
      auto desired = AngleTo(my_eye, last_visible_target_[i]);
      float dyaw = ClampF(WrapDeg(desired[1] - cur_yaw), -kMaxYawStep, kMaxYawStep);
      float dpitch = ClampF(desired[0] - cur_pitch, -kMaxPitchStep, kMaxPitchStep);
      target_yaw = WrapDeg(cur_yaw + dyaw);
      target_pitch = ClampF(cur_pitch + dpitch, -75.0f, 75.0f);
    }

    cmd.angles = {target_pitch, target_yaw, 0.0f};
    cmd.held = held;
    cmd.pressed = pressed;
    last_yaw_[i] = target_yaw;
    last_pitch_[i] = target_pitch;
    active_cmd_[i] = cmd;
  }

  void PerformInPlaceResetArena(int a) {
    const auto& pair =
        lane_mode_ ? kLaneStarts[a] : kArenaStarts[a][arena_start_idx_[a] % kStartsPerArena];
    const std::array<std::array<float, 3>, 2> spawns =
        swap_sides_[a] ? std::array<std::array<float, 3>, 2>{pair[1], pair[0]} : pair;
    const std::array<float, 3> zero_vel = {0.0f, 0.0f, 0.0f};
    float sim_time = static_cast<float>(total_frames_) / 64.0f;
    if (server_) {
      if (auto clk = server_->ReadClock()) sim_time = clk->current_time;
    }

    for (int side = 0; side < 2; ++side) {
      const int i = 2 * a + side;
      const int32_t slot = bot_slots_[i];
      auto sample = observer_->Observe(slot);
      if (!sample || sample->pawn == nullptr) continue;

      const int32_t max_hp = std::max(1, sample->effective_max_health.value_or(sample->max_health));
      static_cast<void>(RestorePawnHealth(sample->pawn, max_hp, 0));

      const auto facing = AngleTo(spawns[side], spawns[1 - side]);
      if (motion_) {
        motion_->set_origin(sample->pawn, spawns[side].data());
        motion_->set_angles(sample->pawn, facing.data());
        motion_->set_velocity(sample->pawn, zero_vel.data());
      }
      static_cast<void>(observer_->SetEyeAngles(sample->pawn, facing));
      static_cast<void>(observer_->SetPracticeStamina(slot, sim_time));
      if (auto fresh = observer_->FreshAbilityTargets(slot)) {
        static_cast<void>(observer_->ApplyAbilityTimers(slot, *fresh));
      }

      last_hp_[i] = static_cast<float>(max_hp);
      last_yaw_[i] = facing[1];
      last_pitch_[i] = facing[0];
      last_seen_age_[i] = 0;
      melee_hold_steps_[i] = 0;
      parry_cd_steps_[i] = 0;
      parry_active_steps_[i] = 0;
      active_cmd_[i] = CommandHook::Command{.angles = facing};
    }
    arena_episode_step_[a] = 0;
    arena_episode_ticks_[a] = 0;
    ++arena_reset_count_[a];
  }

  std::optional<CommandHook::Command> DecideForSlot(int32_t slot) {
    if (!slots_ready_ || !ipc_connected_) return std::nullopt;
    for (int i = 0; i < num_agents_; ++i) {
      if (slot == bot_slots_[i]) {
        auto cmd = active_cmd_[i];
        active_cmd_[i].pressed = 0;  // edge press fires once
        return cmd;
      }
    }
    return std::nullopt;
  }

  bool enabled_ = false;
  bool use_shm_ = false;
  bool enable_rays_ = true;
  bool shaping_outcome_only_ = false;
  bool lane_mode_ = false;
  int port_ = 0;
  int num_arenas_ = 1;
  int num_agents_ = 2;
  std::string shm_path_;
  uint32_t stride_ = 4;
  uint32_t max_episode_ticks_ = kDefaultMaxEpisodeTicks;

  bool engine_ready_ = false;
  bool slots_ready_ = false;
  bool ipc_connected_ = false;
  bool global_reset_pending_ = false;
  bool transmit_bypass_installed_ = false;

  uint32_t total_frames_ = 0;
  uint32_t ticks_since_step_ = 0;
  std::array<bool, kDlRlMaxArenas> arena_reset_pending_{};
  std::array<bool, kDlRlMaxArenas> swap_sides_{};
  std::array<uint32_t, kDlRlMaxArenas> arena_start_idx_{};
  std::array<uint32_t, kDlRlMaxArenas> arena_episode_step_{};
  std::array<uint32_t, kDlRlMaxArenas> arena_episode_ticks_{};
  std::array<uint32_t, kDlRlMaxArenas> arena_reset_count_{};

  std::array<int32_t, kDlRlMaxAgents> bot_slots_{};
  std::array<float, kDlRlMaxAgents> last_hp_{};
  std::array<float, kDlRlMaxAgents> last_yaw_{};
  std::array<float, kDlRlMaxAgents> last_pitch_{};
  void UpdateMeleeParryState(int /*a*/, int i0, int i1,
                             const std::optional<PawnObserver::Sample>& s0,
                             const std::optional<PawnObserver::Sample>& s1) {
    const int pair[2] = {i0, i1};
    for (int idx = 0; idx < 2; ++idx) {
      const int i = pair[idx];
      if ((active_cmd_[i].held & kBtnMelee) != 0) {
        melee_hold_steps_[i] = std::min<uint32_t>(melee_hold_steps_[i] + 1, 32);
      } else {
        melee_hold_steps_[i] = 0;
      }
      if (parry_cd_steps_[i] > 0) --parry_cd_steps_[i];
      if (parry_active_steps_[i] > 0) --parry_active_steps_[i];
      if ((active_cmd_[i].held & kBtnParry) != 0 && parry_cd_steps_[i] == 0) {
        parry_cd_steps_[i] = 80;     // ~5.0 s at 16 Hz (Deadlock missed-parry CD)
        parry_active_steps_[i] = 10; // ~0.625 s active parry window
      }
    }
    // Reset parry CD on successful close-range heavy-melee parry (matching Deadlock rules).
    if (s0 && s1) {
      const float dist = std::hypot(static_cast<float>(s0->x - s1->x),
                                    static_cast<float>(s0->y - s1->y));
      if (dist < 420.0f) {
        if (parry_active_steps_[i0] > 0 && melee_hold_steps_[i1] >= 2) {
          parry_cd_steps_[i0] = 0;
        }
        if (parry_active_steps_[i1] > 0 && melee_hold_steps_[i0] >= 2) {
          parry_cd_steps_[i1] = 0;
        }
      }
    }
  }

  std::array<uint32_t, kDlRlMaxAgents> last_seen_age_{};
  std::array<uint32_t, kDlRlMaxAgents> melee_hold_steps_{};
  std::array<uint32_t, kDlRlMaxAgents> parry_cd_steps_{};
  std::array<uint32_t, kDlRlMaxAgents> parry_active_steps_{};
  std::array<bool, kDlRlMaxAgents> has_visible_target_{};
  std::array<std::array<float, 3>, kDlRlMaxAgents> last_visible_target_{};
  std::array<CommandHook::Command, kDlRlMaxAgents> active_cmd_{};

  std::optional<EngineServer> server_;
  std::optional<NativeTrace> trace_;
  std::optional<PawnMotion> motion_;
  std::optional<PawnObserver> observer_;
  std::optional<CommandHook> command_hook_;

  RlShmLayout* shm_ = nullptr;
#if defined(_WIN32)
  SOCKET client_sock_ = INVALID_SOCKET;
#endif
  double ipc_us_sum_ = 0.0;
  uint64_t ipc_count_ = 0;
};

RlBridgeImpl& GetBridge() {
  static RlBridgeImpl bridge;
  return bridge;
}

}  // namespace

void RlBridge::OnGameFrame(bool simulating) {
  static std::atomic<int> init_state{0};  // 0=uninit, 1=disabled, 2=enabled
  int state = init_state.load(std::memory_order_relaxed);
  if (state == 0) {
    const bool enabled = GetBridge().InitFromEnv();
    state = enabled ? 2 : 1;
    init_state.store(state, std::memory_order_relaxed);
  }
  if (state == 2) {
    GetBridge().OnGameFrame(simulating);
  }
}

}  // namespace modlock::gameinterop
