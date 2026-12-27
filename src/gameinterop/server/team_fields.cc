#include "gameinterop/team_fields.h"

#include <algorithm>

#include "gameinterop/live_memory.h"

namespace modlock::gameinterop {
namespace {

// kLongestNumber is the most bytes a 32 bit number takes at seven bits a byte.
constexpr int32_t kLongestNumber = 5;

// kPathWords and kStartWords are what stands before the first path and the
// first start in the engine's lists.
constexpr size_t kPathWords = SerializedFields::kPathListOffset / sizeof(uint32_t);
constexpr size_t kStartWords = SerializedFields::kStartListOffset / sizeof(int32_t);

uint32_t ReadBits(std::span<const uint8_t> data, int32_t start, int32_t count) {
  uint32_t value = 0;
  for (int32_t bit = 0; bit < count; ++bit) {
    const auto at = static_cast<size_t>(start + bit);
    value |= static_cast<uint32_t>((data[at / 8] >> (at % 8)) & 1) << bit;
  }
  return value;
}

void WriteBits(std::span<uint8_t> data, int32_t start, int32_t count, uint32_t value) {
  for (int32_t bit = 0; bit < count; ++bit) {
    const auto at = static_cast<size_t>(start + bit);
    const auto mask = static_cast<uint8_t>(1u << (at % 8));
    if ((value >> bit) & 1) {
      data[at / 8] |= mask;
    } else {
      data[at / 8] &= static_cast<uint8_t>(~mask);
    }
  }
}

bool Inside(size_t bytes, SerializedFields::Range range) {
  return range.start >= 0 && range.length > 0 &&
         static_cast<size_t>(range.start) + static_cast<size_t>(range.length) <= bytes * 8;
}

// Zigzag packs a signed number as the engine sends an int32 field.
constexpr uint32_t Zigzag(int32_t value) {
  return (static_cast<uint32_t>(value) << 1) ^ static_cast<uint32_t>(value >> 31);
}

constexpr int32_t FromZigzag(uint32_t value) {
  return static_cast<int32_t>(value >> 1) ^ -static_cast<int32_t>(value & 1);
}

// EntryOf drops a packed path's third step.
constexpr uint32_t EntryOf(uint32_t packed) {
  return packed & ~uint32_t{0x7ff};
}

constexpr int OtherTeam(int team) {
  return 5 - team;
}

}  // namespace

SerializedFields::SerializedFields(const void* entity) {
  const auto* paths = ReadAt<const uint8_t*>(entity, kPathsOffset);
  starts_ = ReadAt<const void*>(entity, kStartsOffset);
  const auto* data = ReadAt<const uint8_t*>(entity, kDataOffset);
  const auto count = ReadAt<int32_t>(entity, kCountOffset);
  bits_ = ReadAt<int32_t>(entity, kBitsOffset);
  if (paths == nullptr || starts_ == nullptr || data == nullptr || bits_ <= 0 ||
      count != ReadAt<int32_t>(paths, kPathCountOffset) || count <= 0) {
    bits_ = 0;
    return;
  }
  paths_ = {reinterpret_cast<const uint32_t*>(paths + kPathListOffset), static_cast<size_t>(count)};
  data_ = {data, (static_cast<size_t>(bits_) + 7) / 8};
}

SerializedFields::Range SerializedFields::At(size_t field) const {
  const auto start = [&](size_t at) {
    return ReadAt<int32_t>(starts_, kStartListOffset + at * sizeof(int32_t));
  };
  const auto first = start(field);
  return {first, (field + 1 < paths_.size() ? start(field + 1) : bits_) - first};
}

std::optional<uint32_t> ReadFieldNumber(std::span<const uint8_t> data,
                                        SerializedFields::Range range) {
  if (!Inside(data.size(), range)) {
    return std::nullopt;
  }
  if (range.length == 1) {
    return ReadBits(data, range.start, 1);
  }
  if (range.length % 8 != 0 || range.length / 8 > kLongestNumber) {
    return std::nullopt;
  }
  uint32_t value = 0;
  for (int32_t byte = 0; byte < range.length / 8; ++byte) {
    value |= ReadBits(data, range.start + byte * 8, 7) << (byte * 7);
  }
  return value;
}

bool WriteFieldNumber(std::span<uint8_t> data, SerializedFields::Range range, uint32_t value) {
  if (!Inside(data.size(), range)) {
    return false;
  }
  if (range.length == 1) {
    if (value > 1) {
      return false;
    }
    WriteBits(data, range.start, 1, value);
    return true;
  }
  const int32_t bytes = range.length / 8;
  if (range.length % 8 != 0 || bytes > kLongestNumber ||
      (bytes < kLongestNumber && (value >> (bytes * 7)) != 0)) {
    return false;
  }
  // Every byte but the last says that another follows, even when the rest of
  // the number is zero.
  for (int32_t byte = 0; byte < bytes; ++byte) {
    const uint32_t more = byte + 1 < bytes ? 0x80 : 0;
    WriteBits(data, range.start + byte * 8, 8, ((value >> (byte * 7)) & 0x7f) | more);
  }
  return true;
}

bool NamesList(std::span<const uint32_t> chosen, int32_t root) {
  if (root < 0) {
    return false;
  }
  const auto first = std::ranges::lower_bound(chosen, PackPath({root}));
  return first != chosen.end() && UnpackPath(*first).root == root;
}

bool ListedFields::Replace(const SerializedFields& fields, std::span<const uint32_t> chosen,
                           std::span<const HandleList> lists, bool entering) {
  const auto replaced = [&](const HandleList& list) {
    return list.root >= 0 && (entering || NamesList(chosen, list.root));
  };
  if (std::ranges::none_of(lists, replaced)) {
    return false;
  }
  paths_.assign(kPathWords, 0);
  starts_.assign(kStartWords, 0);
  data_.clear();
  bits_ = 0;
  chosen_.clear();

  const auto paths = fields.Paths();
  size_t next = 0;
  for (size_t field = 0; field < paths.size(); ++field) {
    const bool sent = next < chosen.size() && chosen[next] == paths[field];
    next += sent ? 1 : 0;

    const auto path = UnpackPath(paths[field]);
    const auto list = std::ranges::find_if(
        lists, [&](const HandleList& each) { return path.root == each.root && replaced(each); });
    if (list == lists.end()) {
      // Copy any other field as it is.
      Append(paths[field]);
      const auto range = fields.At(field);
      for (int32_t bit = 0; bit < range.length; bit += 32) {
        const auto count = std::min(range.length - bit, 32);
        AppendBits(ReadBits(fields.Data(), range.start + bit, count), count);
      }
      if (sent) {
        chosen_.push_back(paths[field]);
      }
      continue;
    }
    if (path.entry >= 0) {
      continue;
    }

    // The list's size stands before its entries.
    Append(paths[field]);
    AppendNumber(static_cast<uint32_t>(list->handles.size()));
    chosen_.push_back(paths[field]);
    for (size_t entry = 0; entry < list->handles.size(); ++entry) {
      const auto packed = PackPath({path.root, static_cast<int32_t>(entry)});
      Append(packed);
      AppendNumber(SentHandle(list->handles[entry]));
      chosen_.push_back(packed);
    }
  }
  // The walk stops choosing at a path that is not among the encoded fields.
  return next == chosen.size();
}

void ListedFields::Install(void* entity) {
  const auto count = static_cast<uint32_t>(paths_.size() - kPathWords);
  WriteAt(paths_.data(), SerializedFields::kPathCountOffset, count);
  // The writer copies whole words, which can reach past the last field.
  data_.resize((static_cast<size_t>(bits_) + 7) / 8 + sizeof(uint64_t));
  WriteAt(entity, SerializedFields::kPathsOffset, paths_.data());
  WriteAt(entity, SerializedFields::kStartsOffset, starts_.data());
  WriteAt(entity, SerializedFields::kDataOffset, data_.data());
  WriteAt(entity, SerializedFields::kCountOffset, count);
  WriteAt(entity, SerializedFields::kBitsOffset, bits_);
}

void ListedFields::Append(uint32_t path) {
  paths_.push_back(path);
  starts_.push_back(bits_);
}

void ListedFields::AppendBits(uint32_t value, int32_t count) {
  data_.resize((static_cast<size_t>(bits_ + count) + 7) / 8);
  WriteBits(data_, bits_, count, value);
  bits_ += count;
}

void ListedFields::AppendNumber(uint32_t value) {
  for (; value >= 0x80; value >>= 7) {
    AppendBits((value & 0x7f) | 0x80, 8);
  }
  AppendBits(value, 8);
}

bool ViewTeams(const SerializedFields& fields, std::span<const uint32_t> chosen,
               const TeamLayout& layout, int viewer_team, bool entity_is_rivals, bool entering,
               const RivalQuestion& is_rival, ViewedFields& out) {
  out.paths.clear();
  out.data.clear();
  if (layout.minimap < 0 && !entering &&
      !std::ranges::binary_search(chosen, PackPath({layout.team}))) {
    return false;
  }
  const auto paths = fields.Paths();
  bool changed = false;
  bool added = false;

  // Copy the shared bits before the first change to them.
  const auto replace = [&](size_t field, uint32_t value) {
    if (out.data.empty()) {
      out.data.assign(fields.Data().begin(), fields.Data().end());
    }
    return WriteFieldNumber(out.data, fields.At(field), value);
  };

  // The engine keeps the other team's list from a client and then chose no
  // field of it. An entry sent anyway would arrive without the list's size.
  const bool list_sent = entering && NamesList(chosen, layout.minimap);

  // The entry of a list the walk is inside, or the field when it has none.
  uint32_t part = 0;
  bool entry_rivals = false;
  bool entry_new = false;

  size_t next = 0;
  for (size_t field = 0; field < paths.size(); ++field) {
    if (field == 0 || EntryOf(paths[field]) != part) {
      // Outside a full state, only the entries the engine chose a field of can
      // change.
      if (!entering) {
        if (next == chosen.size()) {
          break;
        }
        const auto first = paths.begin() + static_cast<ptrdiff_t>(field);
        field = static_cast<size_t>(std::lower_bound(first, paths.end(), EntryOf(chosen[next])) -
                                    paths.begin());
        if (field == paths.size()) {
          break;
        }
      }
      part = EntryOf(paths[field]);
      entry_rivals = false;
      entry_new = false;

      // The entity stands after some of the fields it decides about.
      if (const auto path = UnpackPath(part);
          path.root >= 0 && path.root == layout.minimap && path.entry >= 0) {
        const auto names = PackPath({path.root, path.entry, layout.entity});
        if (const auto at = std::ranges::lower_bound(paths, names);
            at != paths.end() && *at == names) {
          const auto index =
              ReadFieldNumber(fields.Data(), fields.At(static_cast<size_t>(at - paths.begin())));
          const auto entity = index ? FromZigzag(*index) : 0;
          entry_rivals = entity > 0 && is_rival(static_cast<uint32_t>(entity));
        }
        entry_new = list_sent || std::ranges::binary_search(chosen, names);
      }
    }

    const bool sent = next < chosen.size() && chosen[next] == paths[field];
    next += sent ? 1 : 0;
    bool wanted = sent;

    const auto path = UnpackPath(paths[field]);
    if (path.root >= 0 && path.root == layout.team && path.entry < 0) {
      wanted |= entering;
      if (wanted && entity_is_rivals &&
          ReadFieldNumber(fields.Data(), fields.At(field)) == static_cast<uint32_t>(viewer_team)) {
        changed |= replace(field, static_cast<uint32_t>(OtherTeam(viewer_team)));
      }
    } else if (path.root >= 0 && path.root == layout.minimap && path.field >= 0) {
      // Send a rival as an enemy nobody on the client's side sees.
      std::optional<uint32_t> shown;
      if (path.field == layout.visible || path.field == layout.health || path.field == layout.x ||
          path.field == layout.y) {
        shown = 0;
      } else if (path.field == layout.entity_team) {
        shown = Zigzag(OtherTeam(viewer_team));
      }
      if (shown) {
        wanted |= entry_new;
        if (wanted && entry_rivals) {
          changed |= replace(field, *shown);
        }
      }
    }

    added |= wanted && !sent;
    if (wanted) {
      out.paths.push_back(paths[field]);
    }
  }

  // A choice that is not a part of the encoded fields stays as it is.
  if (!added || next != chosen.size()) {
    out.paths.clear();
  }
  return changed || !out.paths.empty();
}

}  // namespace modlock::gameinterop
