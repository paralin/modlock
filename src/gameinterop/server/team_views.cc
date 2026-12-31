#include "modlock/gameinterop/team_views.h"

#include <algorithm>
#include <atomic>
#include <cstddef>
#include <cstring>
#include <iostream>
#include <mutex>
#include <optional>
#include <span>
#include <string_view>
#include <unordered_map>
#include <utility>
#include <vector>

#if defined(_WIN32)
#include <safetyhook.hpp>
#endif

#include "gameinterop/live_memory.h"
#include "gameinterop/team_fields.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/full_updates.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/player_squads.h"
#include "modlock/gameinterop/player_teams.h"
#include "modlock/gameinterop/transmit_hook.h"
#include "modlock/gameinterop/virtual_slots.h"
#include "modlock/gameinterop/vtable_slot_hook.h"

namespace modlock::gameinterop {

#if defined(_WIN32)
namespace {

constexpr char kFlattenedSerializersVersion[] = "FlattenedSerializersVersion001";

// Whose an entity is, as the engine thread last saw it. The snapshot threads
// read it while they write, which the engine starts after the transmit pass
// that fills it.
constexpr uint8_t kNobodys = 0;
constexpr uint8_t kTeamList = 0xff;

constexpr uint8_t OwnerOf(int32_t slot) {
  return static_cast<uint8_t>(slot + 1);
}

std::array<std::atomic<uint8_t>, TransmitSet::kEntityCount> g_owners;

// The team of each player slot.
std::array<std::atomic<uint8_t>, kMaxPlayerSlots> g_teams;
std::atomic<bool> g_enabled{false};

// Viewer bitmasks of players whose hero icons are hidden on the minimap.
std::array<std::atomic<uint64_t>, kMaxPlayerSlots> g_minimap_hidden{};
std::atomic<bool> g_has_minimap_hidden{false};

// PlayerList is one list of a team entity, as the engine thread last saw it.
struct PlayerList {
  std::atomic<int32_t> count{0};
  std::array<std::atomic<uint32_t>, kMaxPlayerSlots> handles;

  // Take copies the entity's list and returns whether it changed.
  bool Take(const void* entity, size_t offset) {
    const auto* from = ReadAt<const uint8_t*>(entity, offset + kHandlesOffset);
    const auto now = from ? std::clamp(ReadAt<int32_t>(entity, offset), 0, kMaxPlayerSlots) : 0;
    bool changed = count.exchange(now, std::memory_order_relaxed) != now;
    for (int32_t at = 0; at < now; ++at) {
      const auto handle = ReadAt<uint32_t>(from, static_cast<size_t>(at) * sizeof(uint32_t));
      changed |= handles[at].exchange(handle, std::memory_order_relaxed) != handle;
    }
    return changed;
  }

  // kHandlesOffset is where a CNetworkUtlVectorBase points at its entries, after
  // their count.
  static constexpr size_t kHandlesOffset = 8;
};

struct Roster {
  // The index of the team entity.
  std::atomic<uint32_t> entity{0};
  PlayerList controllers;
  PlayerList pawns;
};

std::array<Roster, 2> g_rosters;

std::atomic<void*> g_write_fields{nullptr};
safetyhook::InlineHook* g_write_enter = nullptr;

// g_entering is true while this thread writes an entity that a client is about
// to create.
thread_local bool g_entering = false;

bool IsRival(int32_t viewer, uint8_t owner) {
  if (owner == kNobodys || owner == kTeamList) {
    return false;
  }
  const int32_t slot = owner - 1;
  return slot != viewer && !SameSquad(viewer, slot);
}

bool IsMinimapHidden(int32_t viewer, uint8_t owner) {
  if (owner == kNobodys || owner == kTeamList || !IsPlayerSlot(viewer)) {
    return false;
  }
  const int32_t slot = owner - 1;
  if (!IsPlayerSlot(slot)) {
    return false;
  }
  return (g_minimap_hidden[slot].load(std::memory_order_relaxed) & (uint64_t{1} << viewer)) != 0;
}

uint8_t OwnerAt(uint32_t index) {
  return index < g_owners.size() ? g_owners[index].load(std::memory_order_relaxed) : kNobodys;
}

// ShownPlayers fills out with what viewer, on team, receives of one list of the
// team entity at index. A rival stands in the other team's list.
void ShownPlayers(int32_t viewer, int team, uint32_t index, PlayerList Roster::* list,
                  std::vector<uint32_t>& out) {
  enum class Whom { kEveryone, kRivals, kOthers };
  out.clear();
  const auto add = [&](const Roster& roster, Whom whom) {
    const auto& from = roster.*list;
    const auto count = from.count.load(std::memory_order_relaxed);
    for (int32_t at = 0; at < count; ++at) {
      const auto handle = from.handles[at].load(std::memory_order_relaxed);
      const bool rival = IsRival(viewer, OwnerAt(EntityIndexOf(handle)));
      if (whom == Whom::kEveryone || rival == (whom == Whom::kRivals)) {
        out.push_back(handle);
      }
    }
  };
  const auto& own = g_rosters[team - kFirstPlayingTeam];
  if (own.entity.load(std::memory_order_relaxed) == index) {
    add(own, Whom::kOthers);
    return;
  }
  add(g_rosters[1 - (team - kFirstPlayingTeam)], Whom::kEveryone);
  add(own, Whom::kRivals);
}

// CFlattenedSerializer starts with its class's name. The engine passes a
// handle that holds it.
constexpr size_t kHandleSerializerOffset = 8;

// NameFieldFn names the last step of a packed path: slot 2 of
// CFlattenedSerializers. The name is a CUtlString, one pointer the engine
// allocates and reuses.
using NameFieldFn = void (*)(void* self, const void* handle, uint32_t path, const void* context,
                             int32_t entity, char** name);

// Layouts finds each class's TeamLayout from the names of the fields it sends,
// and keeps it, since the engine makes a class's serializer once.
class Layouts {
 public:
  void SetNameSlot(size_t slot) { name_slot_ = slot; }

  // Of returns the layout of the class handle names. fields is one of its
  // entities, and is_team says whether it is a team entity. A team without
  // players does not name its minimap list, so what one team entity leaves out
  // comes from the next one.
  TeamLayout Of(void* serializers, const void* handle, const SerializedFields& fields,
                bool is_team) {
    const auto* serializer = ReadAt<const void*>(handle, kHandleSerializerOffset);
    const auto* name = ReadAt<const void*>(serializer);
    std::scoped_lock lock(mutex_);
    auto& kept = layouts_[serializer];
    if (kept.name == name && kept.whole) {
      return kept.layout;
    }
    if (kept.name != name) {
      kept = {.name = name};
    }
    auto& layout = kept.layout;
    Read(serializers, handle, fields, layout);
    kept.whole = !is_team || (layout.entity >= 0 && layout.controllers >= 0 && layout.pawns >= 0);
    return layout;
  }

 private:
  struct Kept {
    const void* name = nullptr;
    bool whole = false;
    TeamLayout layout;
  };

  std::string_view Name(void* serializers, const void* handle, uint32_t path) {
    const auto name = (*static_cast<NameFieldFn**>(serializers))[name_slot_];
    name(serializers, handle, path, nullptr, -1, &name_);
    return name_ ? std::string_view(name_) : std::string_view();
  }

  // Read adds the fields that this entity names to layout.
  void Read(void* serializers, const void* handle, const SerializedFields& fields,
            TeamLayout& layout) {
    int32_t root = -1;
    for (const auto packed : fields.Paths()) {
      const auto path = UnpackPath(packed);
      if (path.root < 0) {
        continue;
      }
      if (path.root != root) {
        root = path.root;
        const auto name = Name(serializers, handle, PackPath({root}));
        if (name == "m_iTeamNum") {
          layout.team = root;
        } else if (name == "m_vecFOWEntities") {
          layout.minimap = root;
        } else if (name == "m_aPlayerControllers") {
          layout.controllers = root;
        } else if (name == "m_aPlayers") {
          layout.pawns = root;
        }
      }
      if (root != layout.minimap || path.entry != 0 || path.field < 0) {
        continue;
      }
      const auto name = Name(serializers, handle, packed);
      const std::pair<std::string_view, int32_t*> entry[] = {
          {"m_nEntIndex", &layout.entity},      {"m_nTeam", &layout.entity_team},
          {"m_bVisibleOnMap", &layout.visible}, {"m_nHealthPercent", &layout.health},
          {"m_nPositionX", &layout.x},          {"m_nPositionY", &layout.y},
      };
      for (const auto& [field, step] : entry) {
        if (name == field) {
          *step = path.field;
        }
      }
    }
  }

  std::mutex mutex_;
  std::unordered_map<const void*, Kept> layouts_;
  size_t name_slot_ = 0;
  char* name_ = nullptr;
};

Layouts g_layouts;

// ChosenFields is the engine's CUtlLeanVector of the packed paths to write. Up
// to four stand in the vector itself.
struct ChosenFields {
  static constexpr uint32_t kInline = 4;
  static constexpr uint32_t kCapacityBits = 0x7fffffff;
  int32_t count;
  uint32_t capacity;

  union {
    uint32_t inside[kInline];
    const uint32_t* list;
  };

  std::span<const uint32_t> Paths() const {
    const auto* paths = (capacity & kCapacityBits) > kInline ? list : inside;
    return {paths, static_cast<size_t>(count)};
  }
};

// kEntitySize covers every member of CSerializedEntity that the writer reads.
constexpr size_t kEntitySize = 0x40;

using WriteFieldsFn = bool (*)(void* self, const void* handle, void* out, const void* entity,
                               int32_t index, int32_t flags, const ChosenFields* chosen,
                               int32_t recipient);

// WriteFieldsThunk runs where the engine writes one client the fields it chose
// for one entity.
bool WriteFieldsThunk(void* self, const void* handle, void* out, const void* entity, int32_t index,
                      int32_t flags, const ChosenFields* chosen, int32_t recipient) {
  const auto write = reinterpret_cast<WriteFieldsFn>(g_write_fields.load());
  const auto stock = [&] {
    return write(self, handle, out, entity, index, flags, chosen, recipient);
  };
  const bool ffa = g_enabled.load(std::memory_order_relaxed);
  const bool minimap_hidden = g_has_minimap_hidden.load(std::memory_order_relaxed);
  if ((!ffa && !minimap_hidden) || !IsPlayerSlot(recipient) || !chosen || chosen->count < 0) {
    return stock();
  }
  const auto owner = OwnerAt(static_cast<uint32_t>(index));
  const bool rivals = ffa && IsRival(recipient, owner);
  const int team = g_teams[recipient].load(std::memory_order_relaxed);
  const bool viewed = owner == kTeamList || (ffa && (rivals || (g_entering && owner != kNobodys)));
  if (!viewed || !IsPlayingTeam(team)) {
    return stock();
  }

  const SerializedFields fields(entity);
  if (fields.Paths().empty()) {
    return stock();
  }
  thread_local ViewedFields view;
  const auto layout = g_layouts.Of(self, handle, fields, owner == kTeamList);
  const auto hide_entry = [&](uint32_t at) {
    const auto entry_owner = OwnerAt(at);
    return (ffa && IsRival(recipient, entry_owner)) ||
           (minimap_hidden && IsMinimapHidden(recipient, entry_owner));
  };

  // Give the writer a copy of the entity and of its list with the changes.
  alignas(void*) std::array<uint8_t, kEntitySize> changed;
  std::memcpy(changed.data(), entity, changed.size());
  auto paths = chosen->Paths();
  thread_local ListedFields listed_players;
  bool replaced = false;
  if (ffa && owner == kTeamList &&
      (g_entering || NamesList(paths, layout.controllers) || NamesList(paths, layout.pawns))) {
    thread_local std::vector<uint32_t> controllers;
    thread_local std::vector<uint32_t> pawns;
    const auto at = static_cast<uint32_t>(index);
    ShownPlayers(recipient, team, at, &Roster::controllers, controllers);
    ShownPlayers(recipient, team, at, &Roster::pawns, pawns);
    const HandleList lists[] = {{layout.controllers, controllers}, {layout.pawns, pawns}};
    replaced = listed_players.Replace(fields, paths, lists, g_entering);
    if (replaced) {
      listed_players.Install(changed.data());
      paths = listed_players.Chosen();
    }
  }
  if (!ViewTeams(SerializedFields(changed.data()), paths, layout, team, rivals, g_entering,
                 hide_entry, view) &&
      !replaced) {
    return stock();
  }
  if (!view.data.empty()) {
    // The writer copies whole words, which can reach past the last field.
    view.data.resize(view.data.size() + sizeof(uint64_t));
    WriteAt(changed.data(), SerializedFields::kDataOffset, view.data.data());
  }
  ChosenFields listed = *chosen;
  if (replaced && view.paths.empty()) {
    view.paths.assign(paths.begin(), paths.end());
  }
  if (!view.paths.empty()) {
    listed.count = static_cast<int32_t>(view.paths.size());
    // The writer reads the list from its pointer past four entries.
    view.paths.resize(std::max<size_t>(view.paths.size(), ChosenFields::kInline + 1));
    listed.capacity = static_cast<uint32_t>(view.paths.size());
    listed.list = view.paths.data();
  }
  return write(self, handle, out, changed.data(), index, flags, &listed, recipient);
}

void WriteEnterThunk(void* server, void* info) {
  const bool outer = std::exchange(g_entering, true);
  // Every snapshot thread comes through here, and call would hold one lock for
  // the whole write. The hook outlives the snapshots, so none is needed.
  g_write_enter->unsafe_call<void>(server, info);
  g_entering = outer;
}

}  // namespace

struct TeamViews::Impl {
  struct Offsets {
    size_t team = 0;
    size_t owner = 0;
    size_t pawn = 0;
    size_t hero = 0;
    size_t team_controllers = 0;
    size_t team_pawns = 0;
  } offsets;

  std::optional<FullUpdates> updates;
  std::optional<VtableSlotHook> write_fields;
  safetyhook::InlineHook write_enter;
  std::optional<TransmitHook> transmit;

  // The pawns of the last pass and the player each belonged to.
  std::unordered_map<uint32_t, uint8_t> pawns;
  // The kind of each class seen, by its vtable.
  enum class Kind : uint8_t { kOther, kController, kTeam };
  std::unordered_map<const void*, Kind> kinds;
  // The squads the clients were last sent.
  std::array<uint8_t, kMaxPlayerSlots> squads{};
  // The clients that are due a full update.
  uint64_t due = 0;

  ~Impl() {
    if (g_write_enter != &write_enter) {
      return;
    }
    g_enabled = false;
    g_has_minimap_hidden = false;
    for (auto& mask : g_minimap_hidden) {
      mask.store(0, std::memory_order_relaxed);
    }
    transmit.reset();
    write_fields.reset();
    write_enter.reset();
    g_write_enter = nullptr;
  }

  std::expected<void, std::string> Install(const ModuleImage& engine);
  void Pass(std::span<TransmitSet> sets);
  void TakeRoster(const void* entity, uint32_t index);
  uint8_t FindOwner(void* entities, void* entity);
  Kind KindOf(void* entity);
};

std::expected<void, std::string> TeamViews::Impl::Install(const ModuleImage& engine) {
  // Resolve everything before the first change, so a failure leaves the game
  // stock.
  auto schema = ResolveSchemaSystem();
  if (!schema) {
    return std::unexpected(schema.error());
  }
  const SchemaOffset fields[] = {
      {"CBaseEntity", "m_iTeamNum", 1, &offsets.team},
      {"CBaseEntity", "m_hOwnerEntity", 4, &offsets.owner},
      {"CBasePlayerController", "m_hPawn", 4, &offsets.pawn},
      {"CCitadelPlayerController", "m_hHeroPawn", 4, &offsets.hero},
      {"CTeam", "m_aPlayerControllers", 16, &offsets.team_controllers},
      {"CTeam", "m_aPlayers", 16, &offsets.team_pawns},
  };
  if (auto found = ResolveSchemaOffsets(*schema, "server.dll", fields); !found) {
    return found;
  }
  auto full = FullUpdates::Resolve();
  if (!full) {
    return std::unexpected(full.error());
  }
  updates = *full;
  auto serializers = ResolveEngineInterface(L"networksystem.dll", kFlattenedSerializersVersion);
  if (!serializers) {
    return std::unexpected(serializers.error());
  }
  size_t name_slot = 0;
  size_t write_slot = 0;
  const VirtualSlotIndex slots[] = {{"flattened-serializers.name-field", &name_slot},
                                    {"flattened-serializers.write-fields", &write_slot}};
  if (auto found = ResolveVirtualSlots(slots); !found) {
    return found;
  }
  g_layouts.SetNameSlot(name_slot);
  auto address = ResolveSignature(engine, "network-game-server.write-enter");
  if (!address) {
    return std::unexpected(address.error());
  }

  write_enter = safetyhook::create_inline(*address, reinterpret_cast<void*>(&WriteEnterThunk),
                                          safetyhook::InlineHook::StartDisabled);
  if (!write_enter) {
    return std::unexpected("network-game-server.write-enter hook creation failed");
  }
  g_write_enter = &write_enter;
  if (auto enabled = write_enter.enable(); !enabled) {
    return std::unexpected("network-game-server.write-enter hook activation failed");
  }
  auto hook = VtableSlotHook::Install(*serializers, write_slot,
                                      reinterpret_cast<void*>(&WriteFieldsThunk), &g_write_fields);
  if (!hook) {
    return std::unexpected(hook.error());
  }
  write_fields.emplace(std::move(*hook));
  auto pass = TransmitHook::InstallFinal([this](std::span<TransmitSet> sets) { Pass(sets); });
  if (!pass) {
    return std::unexpected(pass.error());
  }
  transmit.emplace(std::move(*pass));
  return {};
}

uint8_t TeamViews::Impl::FindOwner(void* entities, void* entity) {
  // An ability's projectile is three owners from its player, and a summon's is
  // four. The bound also ends a loop of owners.
  constexpr int kMostOwners = 6;
  for (int owners = 0; entity != nullptr && owners < kMostOwners; ++owners) {
    const auto handle = ReadAt<uint32_t>(entity, offsets.owner);
    if (handle == kInvalidEHandleIndex) {
      return kNobodys;
    }
    if (const auto pawn = pawns.find(handle); pawn != pawns.end()) {
      return pawn->second;
    }
    entity = EntityInstance(entities, handle);
    const auto slot = static_cast<int32_t>(EntityIndexOf(handle)) - 1;
    if (entity && IsPlayerSlot(slot) && KindOf(entity) == Kind::kController) {
      return OwnerOf(slot);
    }
  }
  return kNobodys;
}

// KindOf reads an entity's class. An index does not tell a controller: a server
// for fewer than kMaxPlayerSlots players gives the indexes after its last
// player to other entities, the team entities first.
TeamViews::Impl::Kind TeamViews::Impl::KindOf(void* entity) {
  const auto [known, added] = kinds.try_emplace(ReadAt<const void*>(entity), Kind::kOther);
  if (added) {
    const auto info = SchemaClassOfEntity(entity, ReadLive);
    const auto name = info ? SchemaClassNameOf(*info) : std::string_view();
    if (name == "CCitadelPlayerController") {
      known->second = Kind::kController;
    } else if (name == "CCitadelTeam") {
      known->second = Kind::kTeam;
    }
  }
  return known->second;
}

// TakeRoster keeps the lists of a team entity for the snapshot threads. The
// engine sends the entity of the other team only when that one changes, so when a
// player joins or leaves, the clients on this team are due a full update.
//
// The pawns alone make nobody due. A death adds a pawn to spectate with and a
// respawn takes it away, and the client checks each of these handles before it
// uses one.
void TeamViews::Impl::TakeRoster(const void* entity, uint32_t index) {
  const auto team = ReadAt<uint8_t>(entity, offsets.team);
  auto& roster = g_rosters[team - kFirstPlayingTeam];
  roster.entity.store(index, std::memory_order_relaxed);
  roster.pawns.Take(entity, offsets.team_pawns);
  if (!roster.controllers.Take(entity, offsets.team_controllers)) {
    return;
  }
  for (int32_t slot = 0; slot < kMaxPlayerSlots; ++slot) {
    if (g_teams[slot].load(std::memory_order_relaxed) == team) {
      due |= uint64_t{1} << slot;
    }
  }
}

// Pass runs after the engine chose what each client receives and before it
// encodes any of it, so an entity made in this frame is covered in its first
// snapshot.
void TeamViews::Impl::Pass(std::span<TransmitSet> sets) {
  const bool ffa = g_enabled.load(std::memory_order_relaxed);
  const bool minimap_hidden = g_has_minimap_hidden.load(std::memory_order_relaxed);
  if (!ffa && !minimap_hidden) {
    return;
  }
  const auto entities = ResolveLiveEntitySystem();
  if (!entities) {
    return;
  }
  const auto chunk_at = [&](uint32_t chunk) {
    return ReadAt<const uint8_t*>(*entities, kEntityListOffset + chunk * sizeof(void*));
  };

  // Read each player's team and pawns from the controllers, which hold the
  // first entity indexes.
  std::unordered_map<uint32_t, uint8_t> found;
  const auto* players = chunk_at(0);
  for (int32_t slot = 0; players && slot < kMaxPlayerSlots; ++slot) {
    auto* controller = ReadAt<void*>(
        players, static_cast<size_t>(slot + 1) * kIdentitySize + kIdentityInstanceOffset);
    if (controller && KindOf(controller) != Kind::kController) {
      controller = nullptr;
    }
    const auto team = controller ? ReadAt<uint8_t>(controller, offsets.team) : uint8_t{0};
    const auto before = g_teams[slot].exchange(team, std::memory_order_relaxed);
    if (!controller) {
      continue;
    }
    for (const auto offset : {offsets.pawn, offsets.hero}) {
      if (const auto pawn = ReadAt<uint32_t>(controller, offset); pawn != kInvalidEHandleIndex) {
        found.insert_or_assign(pawn, OwnerOf(slot));
      }
    }
    // A client keeps the teams it was sent for the player's old team.
    if (before != team) {
      due |= uint64_t{1} << slot;
    }
  }

  // Everyone holds a pawn as its last player's.
  for (const auto& [pawn, owner] : found) {
    if (const auto last = pawns.find(pawn); last != pawns.end() && last->second != owner) {
      due = ~uint64_t{0};
    }
  }
  pawns = std::move(found);

  for (uint32_t index = 0; index < g_owners.size(); index += kMaxEntitiesInList) {
    const auto* identities = chunk_at(index / kMaxEntitiesInList);
    for (uint32_t at = 0; at < kMaxEntitiesInList; ++at) {
      uint8_t owner = kNobodys;
      auto* const entity =
          identities ? ReadAt<void*>(identities, at * kIdentitySize + kIdentityInstanceOffset)
                     : nullptr;
      if (entity && IsPlayingTeam(ReadAt<uint8_t>(entity, offsets.team))) {
        const auto handle = ReferenceHandleOf(entity);
        const auto pawn = handle ? pawns.find(*handle) : pawns.end();
        const auto kind = KindOf(entity);
        if (kind == Kind::kTeam) {
          owner = kTeamList;
          if (ffa) {
            TakeRoster(entity, index + at);
          }
        } else if (kind == Kind::kController) {
          owner = OwnerOf(static_cast<int32_t>(index + at) - 1);
        } else if (pawn != pawns.end()) {
          owner = pawn->second;
        } else if (ffa) {
          owner = FindOwner(*entities, entity);
        }
      }
      g_owners[index + at].store(owner, std::memory_order_relaxed);
    }
  }
}
#else
struct TeamViews::Impl {};
#endif

TeamViews::TeamViews(std::unique_ptr<Impl> impl) : impl_(std::move(impl)) {}

TeamViews::TeamViews(TeamViews&&) noexcept = default;
TeamViews& TeamViews::operator=(TeamViews&&) noexcept = default;
TeamViews::~TeamViews() = default;

std::expected<TeamViews, std::string> TeamViews::Install(const ModuleImage& engine) {
#if defined(_WIN32)
  if (g_write_enter) {
    return std::unexpected("team views are already installed");
  }
  auto impl = std::make_unique<Impl>();
  if (auto installed = impl->Install(engine); !installed) {
    return std::unexpected(installed.error());
  }
  return TeamViews(std::move(impl));
#else
  (void)engine;
  return std::unexpected("team views require the Windows host");
#endif
}

void TeamViews::SetEnabled(bool enabled) {
#if defined(_WIN32)
  if (g_enabled.exchange(enabled) != enabled) {
    impl_->due = ~uint64_t{0};
  }
#else
  (void)enabled;
#endif
}

void TeamViews::SetMinimapHidden(int32_t slot, uint64_t hidden_from_mask) {
#if defined(_WIN32)
  if (!IsPlayerSlot(slot)) {
    return;
  }
  const auto before = g_minimap_hidden[slot].exchange(hidden_from_mask, std::memory_order_relaxed);
  bool any = false;
  for (const auto& mask : g_minimap_hidden) {
    if (mask.load(std::memory_order_relaxed) != 0) {
      any = true;
      break;
    }
  }
  g_has_minimap_hidden.store(any, std::memory_order_relaxed);
  if (const auto changed = before ^ hidden_from_mask; changed != 0) {
    impl_->due |= changed;
  }
#else
  (void)slot;
  (void)hidden_from_mask;
#endif
}

void TeamViews::ClearMinimapHidden() {
#if defined(_WIN32)
  uint64_t changed = 0;
  for (auto& mask : g_minimap_hidden) {
    changed |= mask.exchange(0, std::memory_order_relaxed);
  }
  g_has_minimap_hidden.store(false, std::memory_order_relaxed);
  if (changed != 0) {
    impl_->due |= changed;
  }
#endif
}

void TeamViews::Frame() {
#if defined(_WIN32)
  // A player who changed squads looks different to the members of both. While
  // the views are off, nobody was sent a squad.
  for (int32_t slot = 0; slot < kMaxPlayerSlots; ++slot) {
    const auto squad = SquadOf(slot);
    const auto before = std::exchange(impl_->squads[slot], squad);
    if (before == squad || !g_enabled) {
      continue;
    }
    impl_->due |= uint64_t{1} << slot;
    for (int32_t other = 0; other < kMaxPlayerSlots; ++other) {
      const auto its = SquadOf(other);
      if (its != 0 && (its == squad || its == before)) {
        impl_->due |= uint64_t{1} << other;
      }
    }
  }
  if (const auto due = std::exchange(impl_->due, 0)) {
    impl_->updates->Request(due);
  }
#endif
}

}  // namespace modlock::gameinterop
