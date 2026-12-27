#pragma once

#include <cstddef>
#include <cstdint>
#include <functional>
#include <optional>
#include <span>
#include <vector>

#include "modlock/export.h"

namespace modlock::gameinterop {

// SerializedFields reads one entity as the engine encoded it for a snapshot.
// The snapshot jobs of all clients share one encoding, so nothing here writes
// to it.
//
// The offsets are those of networksystem.dll's CSerializedEntity in build 6960,
// as CFlattenedSerializer::WriteFieldList reads them: a sorted list of the
// packed paths of its fields, the bit each one starts at, and the bits.
class MODLOCK_API SerializedFields {
 public:
  static constexpr size_t kPathsOffset = 0x00;
  static constexpr size_t kStartsOffset = 0x08;
  static constexpr size_t kDataOffset = 0x18;
  static constexpr size_t kCountOffset = 0x30;
  static constexpr size_t kBitsOffset = 0x34;
  // kPathCountOffset and kPathListOffset are inside the list at kPathsOffset,
  // and kStartListOffset inside the one at kStartsOffset.
  static constexpr size_t kPathCountOffset = 4;
  static constexpr size_t kPathListOffset = 8;
  static constexpr size_t kStartListOffset = 4;

  explicit SerializedFields(const void* entity);

  // Paths returns the packed path of each field, in the order the fields are
  // written. It is empty when the entity has none.
  std::span<const uint32_t> Paths() const { return paths_; }

  // Range is a field's bits within Data.
  struct Range {
    int32_t start = 0;
    int32_t length = 0;
  };

  Range At(size_t field) const;

  // Data returns the encoded bits, padded to whole bytes.
  std::span<const uint8_t> Data() const { return data_; }

 private:
  std::span<const uint32_t> paths_;
  const void* starts_ = nullptr;
  std::span<const uint8_t> data_;
  int32_t bits_ = 0;
};

// FieldPath is a packed path of up to three steps, such as a list's entry's
// field. A longer path packs to a number with the top bit set, which names an
// entry of a table inside the engine.
struct FieldPath {
  int32_t root = -1;
  int32_t entry = -1;
  int32_t field = -1;
};

// PackPath packs the steps up to the first that is negative.
constexpr uint32_t PackPath(FieldPath path) {
  uint32_t packed = static_cast<uint32_t>(path.root + 1) << 22;
  if (path.entry >= 0) {
    packed |= static_cast<uint32_t>(path.entry + 1) << 11;
    if (path.field >= 0) {
      packed |= static_cast<uint32_t>(path.field + 1);
    }
  }
  return packed;
}

// UnpackPath reverses PackPath. A path of the engine's table gives no steps.
constexpr FieldPath UnpackPath(uint32_t packed) {
  if (packed >> 31) {
    return {};
  }
  return {static_cast<int32_t>(packed >> 22) - 1, static_cast<int32_t>((packed >> 11) & 0x7ff) - 1,
          static_cast<int32_t>(packed & 0x7ff) - 1};
}

// TeamLayout says where one entity class sends the fields that tell a client
// about teams. A step is negative when the class does not send it.
struct TeamLayout {
  // The entity's own team.
  int32_t team = -1;
  // The minimap list of a team entity, and the steps of an entry's fields.
  int32_t minimap = -1;
  int32_t entity = -1;
  int32_t entity_team = -1;
  int32_t visible = -1;
  int32_t health = -1;
  int32_t x = -1;
  int32_t y = -1;
  // The lists of a team entity's players and of their pawns.
  int32_t controllers = -1;
  int32_t pawns = -1;
};

// NamesList returns whether chosen, a sorted list of packed paths, has a path of
// the list at root.
MODLOCK_API bool NamesList(std::span<const uint32_t> chosen, int32_t root);

// SentHandle packs an entity's handle as the engine sends it: the low 14 bits
// of its index below the low 10 of its serial number.
constexpr uint32_t SentHandle(uint32_t handle) {
  return (handle & 0x3fff) | ((handle >> 15) & 0x3ff) << 14;
}

// HandleList is a list of entities and the handles a client receives in it.
struct HandleList {
  int32_t root = -1;
  std::span<const uint32_t> handles;
};

// ListedFields is a private encoding of one entity that holds other handles in
// some of its lists. A number's length depends on its value, so a list with
// other entries moves every field after it, and the shared bits cannot be
// changed in place.
class MODLOCK_API ListedFields {
 public:
  // Replace encodes the entity again with lists in place of its own, and returns
  // whether a client needs that. It replaces each list the engine chose a field
  // of, or every one when the client is about to create the entity, and chooses
  // all of the list. The size a client receives then always matches the entries,
  // whatever the client held before.
  //
  // It returns false when chosen has a path that is not among the encoded
  // fields. The client then receives what the engine chose, with nothing left
  // out.
  bool Replace(const SerializedFields& fields, std::span<const uint32_t> chosen,
               std::span<const HandleList> lists, bool entering);

  // Chosen returns the paths to write.
  std::span<const uint32_t> Chosen() const { return chosen_; }

  // Install points entity, a copy of the engine's, at this encoding, which must
  // outlive it.
  void Install(void* entity);

 private:
  void Append(uint32_t path);
  void AppendBits(uint32_t value, int32_t count);
  void AppendNumber(uint32_t value);

  // Both lists start with the words that stand before the engine's entries.
  std::vector<uint32_t> paths_;
  std::vector<int32_t> starts_;
  std::vector<uint8_t> data_;
  int32_t bits_ = 0;
  std::vector<uint32_t> chosen_;
};

// ViewedFields is what one client receives of an entity in place of what the
// engine encoded.
struct ViewedFields {
  // The paths to write, or empty to write the ones the engine chose.
  std::vector<uint32_t> paths;
  // The bits to write from, or empty to write the engine's own.
  std::vector<uint8_t> data;
};

// RivalQuestion answers whether an entity belongs to a rival of the client.
using RivalQuestion = std::function<bool(uint32_t index)>;

// ViewTeams fills out with the entity as a client on viewer_team, 2 or 3,
// receives it, and returns whether that differs from what the engine encoded.
//
// An entity of a rival on the client's own team is sent on the other team, and
// a minimap entry for one is sent as on the other team and out of sight.
//
// chosen is the paths the engine is about to write, a sorted part of
// fields.Paths(). When entering, the client is about to create the entity from
// the class's shared baseline, and the engine leaves out every field that equals
// the baseline. The baseline holds one team for every client, so ViewTeams
// writes the team of any entity that enters. It also writes all of an entry's
// covered fields when the entry changes the entity it stands for, since the
// client may hold other values than the engine thinks, and those of every entry
// of a list that enters. It never writes a list the engine chose no field of,
// because the engine keeps a team's list from the clients of the other team.
//
// While a client enters nothing, the cost is a search and a walk of the entries
// chosen names, however long the list is.
MODLOCK_API bool ViewTeams(const SerializedFields& fields, std::span<const uint32_t> chosen,
                           const TeamLayout& layout, int viewer_team, bool entity_is_rivals,
                           bool entering, const RivalQuestion& is_rival, ViewedFields& out);

// ReadFieldNumber decodes a bool or a whole number the engine sent in bits,
// without undoing the zigzag of a signed one. It returns nothing for a length
// no such field has.
MODLOCK_API std::optional<uint32_t> ReadFieldNumber(std::span<const uint8_t> data,
                                                    SerializedFields::Range range);

// WriteFieldNumber encodes value in exactly the bits another number took, so
// every later field stays where it is. It returns false, and writes nothing,
// when value does not fit or no number has that length.
MODLOCK_API bool WriteFieldNumber(std::span<uint8_t> data, SerializedFields::Range range,
                                  uint32_t value);

}  // namespace modlock::gameinterop
