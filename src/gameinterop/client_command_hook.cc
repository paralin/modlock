#include "modlock/gameinterop/client_command_hook.h"

#include <algorithm>
#include <array>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <optional>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/native_memory.h"
#include "modlock/gameinterop/thunk_owner.h"
#include "modlock/gameinterop/virtual_slots.h"

#if defined(_WIN32)
#include <windows.h>
#endif

namespace modlock::gameinterop {
namespace {
// CCommand layout in the x64 SDK (public/tier1/{convar,utlvector,
// utlvectormemory}.h): an int m_nArgv0Size, then three
// CUtlVectorFixedGrowable of 536 bytes each, whose int count leads and whose
// buffer pointer follows at +8: m_ArgSBuffer at +8, m_ArgvBuffer at +544 and
// the char* m_Args at +1080.
constexpr size_t kArgv0Size = 0;
constexpr size_t kArgSCount = 8;
constexpr size_t kArgSData = 16;
constexpr size_t kArgsCount = 1080;
constexpr size_t kArgsData = 1088;
constexpr int32_t kMaxCommandLength = 512;

template <typename T>
bool ReadAt(const BoundedReader& read, const void* base, size_t offset, T* out) {
  return read(static_cast<const unsigned char*>(base) + offset, out, sizeof(T));
}

#if defined(_WIN32)
using CommandFn = void (*)(void*, int32_t, void*);
CommandFn g_original = nullptr;
ClientCommandHook::Handler* g_handler = nullptr;
ClientCommandHook::TeamRoute* g_route = nullptr;

// Preserve call-through for a dispatch already entering the old thunk.
void ClearThunkState() {
  g_handler = nullptr;
  g_route = nullptr;
}

// RouteTeam asks the route where a changeteam for a playing side goes, and
// rewrites the command when it goes to the other side. An unexpected command
// layout leaves the player's choice, which the route's owner then corrects.
void RouteTeam(int32_t slot, std::string_view command, void* args) {
  constexpr std::string_view kName = "changeteam ";
  if (g_route == nullptr || !command.starts_with(kName)) {
    return;
  }
  auto side = command.substr(kName.size());
  const auto first = side.find_first_not_of(" \t\"");
  const auto last = side.find_last_not_of(" \t\"");
  side = first == std::string_view::npos ? std::string_view{} : side.substr(first, last - first + 1);
  if (side != "2" && side != "3") {
    return;
  }
  const int32_t chosen = side[0] - '0';
  int32_t team = chosen;
  if (!(*g_route)(slot, team) && std::getenv("MODLOCK_TEAM_ROUTE_PROBE") != nullptr) {
    team = 5 - chosen;  // PROBE ONLY: send every choice to the other side.
  }
  if (team == chosen) {
    return;
  }
  const bool routed = RouteTeamArgument(args, team, ReadNative, WriteNative);
  if (!routed || InteropTraceEnabled()) {
    std::fprintf(stderr, "[modlock] client command slot %d: changeteam %d %s team %d\n", slot,
                 chosen, routed ? "routed to" : "could not be routed to", team);
    std::fflush(stderr);
  }
}

// CCommand::m_ArgSBuffer is the first CUtlVectorFixedGrowable after an int.
// In the x64 SDK, its count is at +8 and allocator pointer at +16.
// Layout: SDK public/tier1/{convar,utlvector,utlvectormemory}.h.
// Copy through the OS so an incompatible command layout is forwarded untouched
// instead of dereferenced.
std::string ReadCommand(void* args) {
  // Read the argument count and buffer.
  if (args == nullptr) {
    return {};
  }
  int32_t count = 0;
  const char* data = nullptr;
  const auto* base = static_cast<const unsigned char*>(args);
  if (!ReadNative(base + 8, &count, sizeof(count)) || count <= 0 || count > 512 ||
      !ReadNative(base + 16, &data, sizeof(data)) || data == nullptr) {
    return {};
  }

  // Copy the text and cut it at its terminator.
  std::array<char, 512> text{};
  if (!ReadNative(data, text.data(), count)) {
    return {};
  }
  const auto* end = static_cast<const char*>(std::memchr(text.data(), '\0', count));
  if (end == nullptr) {
    return {};
  }
  return std::string(text.data(), static_cast<size_t>(end - text.data()));
}

// Source2GameClients001::ClientCommand is slot 17 in the pinned SDK.
// Intercept at the server ingress: the controller callback only sees commands
// the game recognizes, so new trial commands never reach that later callback.
void CommandThunk(void* self, int32_t slot, void* args) {
  const auto state = ConnectionTracker::StateForSlot(slot);
  if (g_handler != nullptr && state.occupied && !state.is_bot && state.xuid != 0) {
    // Read the command.
    auto command = ReadCommand(args);

    // Source console command names are case-insensitive; preserve argument case.
    const auto end = command.find_first_of(" \t");
    std::transform(command.begin(),
                   end == std::string::npos ? command.end() : command.begin() + end,
                   command.begin(),
                   [](unsigned char c) { return c >= 'A' && c <= 'Z' ? c + ('a' - 'A') : c; });
    if (InteropTraceEnabled() &&
        (command.starts_with("selecthero ") || command.starts_with("changeteam "))) {
      std::fprintf(stderr, "[modlock] client command slot %d: %s\n", slot, command.c_str());
      std::fflush(stderr);
    }
    if (!command.empty() && (*g_handler)(slot, command)) {
      return;
    }
    RouteTeam(slot, command, args);
  }
  if (g_original != nullptr) {
    g_original(self, slot, args);
  }
}
#endif
}  // namespace

bool RouteTeamArgument(void* args, int32_t team, const BoundedReader& read,
                       const BoundedWriter& write) {
  // Check the argument vector: exactly changeteam and one playing side.
  if (args == nullptr || (team != 2 && team != 3)) {
    return false;
  }
  int32_t argc = 0;
  char** argv = nullptr;
  std::array<char*, 2> words{};
  if (!ReadAt(read, args, kArgsCount, &argc) || argc != 2 ||
      !ReadAt(read, args, kArgsData, &argv) || argv == nullptr ||
      !read(argv, words.data(), sizeof(words)) || words[0] == nullptr || words[1] == nullptr) {
    return false;
  }
  std::array<char, 11> name{};
  std::array<char, 2> side{};
  if (!read(words[0], name.data(), name.size()) || !read(words[1], side.data(), side.size())) {
    return false;
  }
  std::transform(name.begin(), name.end(), name.begin(),
                 [](unsigned char c) { return c >= 'A' && c <= 'Z' ? c + ('a' - 'A') : c; });
  if (std::memcmp(name.data(), "changeteam", name.size()) != 0 || side[1] != '\0' ||
      (side[0] != '2' && side[0] != '3')) {
    return false;
  }

  // Find the same side in the argument text: it must be the only character
  // after the name apart from blanks and quotes.
  int32_t argv0 = 0;
  int32_t count = 0;
  char* data = nullptr;
  std::array<char, kMaxCommandLength> text{};
  if (!ReadAt(read, args, kArgv0Size, &argv0) || !ReadAt(read, args, kArgSCount, &count) ||
      count <= 0 || count > kMaxCommandLength || argv0 < 0 || argv0 >= count ||
      !ReadAt(read, args, kArgSData, &data) || data == nullptr ||
      !read(data, text.data(), static_cast<size_t>(count))) {
    return false;
  }
  std::optional<int32_t> digit;
  for (int32_t index = argv0; index < count && text[index] != '\0'; ++index) {
    const char c = text[index];
    if (c == side[0] && !digit) {
      digit = index;
    } else if (c != ' ' && c != '\t' && c != '"') {
      return false;
    }
  }
  if (!digit) {
    return false;
  }

  // Write the text first, then the vector the game's handler parses.
  const char routed = static_cast<char>('0' + team);
  return write(data + *digit, &routed, 1) && write(words[1], &routed, 1);
}

struct ClientCommandHook::Impl {
  Handler handler;
  TeamRoute route;
  // Restore dispatch and release the borrowed handler before destroying it.
  std::optional<ThunkOwner> owner;
};

ClientCommandHook::ClientCommandHook(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

ClientCommandHook::ClientCommandHook(ClientCommandHook&&) noexcept = default;
ClientCommandHook& ClientCommandHook::operator=(ClientCommandHook&&) noexcept = default;
ClientCommandHook::~ClientCommandHook() = default;

std::expected<ClientCommandHook, std::string> ClientCommandHook::Install(Handler handler,
                                                                        TeamRoute route) {
#if defined(_WIN32)
  // Install once.
  if (g_handler != nullptr || !handler) {
    return std::unexpected("client command hook already installed or handler absent");
  }

  // Find the game clients interface and the command slot.
  const auto resolved = ResolveEngineInterface(L"server.dll", "Source2GameClients001");
  if (!resolved) {
    return std::unexpected(resolved.error());
  }
  void* clients = *resolved;
  const auto slot = ResolveVirtualSlot("game-clients.command");
  if (!slot) {
    return std::unexpected(slot.error());
  }

  // Swap the slot and publish the thunk state.
  auto impl = std::make_unique<Impl>();
  impl->handler = std::move(handler);
  impl->route = std::move(route);
  auto hook = VtableSlotHook::Install(clients, *slot, reinterpret_cast<void*>(&CommandThunk));
  if (!hook) {
    return std::unexpected(hook.error());
  }
  g_original = reinterpret_cast<CommandFn>(hook->Original());
  impl->owner.emplace(std::move(*hook), &ClearThunkState);
  g_handler = &impl->handler;
  g_route = impl->route ? &impl->route : nullptr;
  return ClientCommandHook(std::move(impl));

#else
  // Other platforms have no native server.
  (void)handler;
  (void)route;
  return std::unexpected("client command hook requires the Windows host build");
#endif
}
}  // namespace modlock::gameinterop
