#include "modlock/gameinterop/item_quality.h"

#include <algorithm>
#include <iterator>
#include <vector>

#include "gameinterop/utl_vector.h"
#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {

namespace {

// kMaxItemList bounds the lists read from an item's definition; the longest
// has a few dozen entries.
constexpr int32_t kMaxItemList = 1024;

// SubclassName mirrors the game's CSubclassName, which holds the id of the
// entry it names.
struct SubclassName {
  const char* name;
  uint32_t id;
};

static_assert(sizeof(SubclassName) == 16);

// ItemList reads the list at offset in an item's definition.
template <typename T>
std::expected<std::span<const T>, std::string> ItemList(const AbilityDefinitions::Definition& item,
                                                        size_t offset) {
  const auto list = ReadUtlVector<T>(
      static_cast<const unsigned char*>(item.native_definition_pointer) + offset, kMaxItemList);
  if (!list) {
    return std::unexpected("cannot read the definition of " + item.name);
  }
  return std::span<const T>(list->data, static_cast<size_t>(list->count));
}

}  // namespace

std::expected<ItemQualities, std::string> ItemQualities::Resolve(void* schema) {
  // Read each quality's bit, and the tier of an item without one, by name.
  ItemQualities qualities;

  const struct {
    const char* enum_name;
    const char* name;
    uint32_t* value;
  } values[] = {
      {"AbilityUpgradeBits_t", "ABILITY_UPGRADE_BIT_TIER_1", &qualities.enhanced_},
      {"AbilityUpgradeBits_t", "ABILITY_UPGRADE_BIT_CORRUPTED", &qualities.corrupted_},
      {"EModTier_t", "EModTier_Invalid", &qualities.no_tier_},
  };

  for (const auto& [enum_name, name, out] : values) {
    const auto value = SchemaEnumValueOf(schema, "server.dll", enum_name, name);
    if (!value) {
      return std::unexpected(value.error());
    }
    *out = static_cast<uint32_t>(*value);
  }

  // Find the fields of an item's definition; the corrupted version's are nested.
  size_t corrupted = 0, upgrade = 0, properties = 0, modifiers = 0;

  const struct {
    const char* class_name;
    const char* field;
    size_t* offset;
  } fields[] = {
      {"CitadelAbilityVData", "m_vecAbilityUpgrades", &qualities.upgrades_},
      {"CitadelItemVData", "m_vecComponentItems", &qualities.components_},
      {"CitadelItemVData", "m_eChristmasBrokerTier", &qualities.christmas_tier_},
      {"CitadelItemVData", "m_CorruptedItemInfo", &corrupted},
      {"CorruptedItemInfo_t", "m_Upgrade", &upgrade},
      {"CorruptedItemInfo_t", "m_vecIntrinsicModifiers", &modifiers},
      {"AbilityUpgrade_t", "m_vecPropertyUpgrades", &properties},
  };

  for (const auto& [class_name, name, offset] : fields) {
    const auto field = SchemaFieldOf(schema, "server.dll", class_name, name);
    if (!field) {
      return std::unexpected(std::string(class_name) + "." + name + ": " + field.error());
    }
    *offset = field->offset;
  }
  qualities.corrupted_upgrades_ = corrupted + upgrade + properties;
  qualities.corrupted_modifiers_ = corrupted + modifiers;
  return qualities;
}

ItemQuality ItemQualities::Of(uint32_t bits) const {
  return {.enhanced = (bits & enhanced_) != 0, .corrupted = (bits & corrupted_) != 0};
}

uint32_t ItemQualities::With(uint32_t bits, ItemQuality quality) const {
  bits &= ~(enhanced_ | corrupted_);
  return bits | (quality.enhanced ? enhanced_ : 0) | (quality.corrupted ? corrupted_ : 0);
}

std::expected<ItemQuality, std::string> ItemQualities::Offered(
    const AbilityDefinitions::Definition& item) const {
  // A version exists when the definition lists something it adds. Only the
  // counts are read, so the entries' type does not matter.
  bool listed[3] = {};
  const size_t lists[] = {upgrades_, corrupted_upgrades_, corrupted_modifiers_};
  for (size_t i = 0; i < std::size(lists); ++i) {
    const auto list = ItemList<unsigned char>(item, lists[i]);
    if (!list) {
      return std::unexpected(list.error());
    }
    listed[i] = !list->empty();
  }

  // The game corrupts every Christmas item, though none lists a bonus.
  const auto* definition = static_cast<const unsigned char*>(item.native_definition_pointer);
  const bool christmas = definition[christmas_tier_] != no_tier_;
  return ItemQuality{.enhanced = listed[0], .corrupted = listed[1] || listed[2] || christmas};
}

std::expected<ItemQuality, std::string> ItemQualities::Carried(
    const PawnObserver::Ability& item, std::span<const PawnObserver::Ability> before,
    std::span<const PawnObserver::Ability> after, const AbilityDefinitions& definitions) const {
  // Walk the item's components and theirs, since the shop also takes a
  // component of a component the hero lacks. parts grows as the walk finds
  // more, and lists each item once.
  std::vector<uint32_t> parts{item.subclass_id};
  for (size_t i = 0; i < parts.size(); ++i) {
    const auto definition = definitions.Find(parts[i]);
    if (!definition) {
      return std::unexpected(definition.error());
    }
    const auto components = ItemList<SubclassName>(*definition, components_);
    if (!components) {
      return std::unexpected(components.error());
    }
    for (const auto& component : *components) {
      if (!std::ranges::contains(parts, component.id)) {
        parts.push_back(component.id);
      }
    }
  }

  // Join the qualities of the components the purchase used up.
  ItemQuality carried;
  for (const auto& held : before) {
    if (held.subclass_id == item.subclass_id || !std::ranges::contains(parts, held.subclass_id) ||
        std::ranges::contains(after, held.handle, &PawnObserver::Ability::handle)) {
      continue;
    }
    const auto quality = Of(UpgradeBits(held.upgrade_info));
    carried.enhanced |= quality.enhanced;
    carried.corrupted |= quality.corrupted;
  }

  // Keep what the game offers for the new item.
  const auto definition = definitions.Find(item.subclass_id);
  if (!definition) {
    return std::unexpected(definition.error());
  }
  const auto offered = Offered(*definition);
  if (!offered) {
    return std::unexpected(offered.error());
  }
  return ItemQuality{.enhanced = carried.enhanced && offered->enhanced,
                     .corrupted = carried.corrupted && offered->corrupted};
}

}  // namespace modlock::gameinterop
