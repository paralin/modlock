#include "modlock/gameinterop/item_quality.h"

#include <array>
#include <cstring>
#include <map>
#include <string>
#include <vector>

#include "gameinterop/schema_layout.h"
#include "gameinterop/utl_vector.h"
#include "gtest/gtest.h"
#include "tests/fake_schema_system.h"

namespace {
namespace schema = modlock::gameinterop::schema;
using modlock::gameinterop::AbilityDefinitions;
using modlock::gameinterop::ItemQualities;
using modlock::gameinterop::ItemQuality;
using modlock::gameinterop::PackUpgradeInfo;
using modlock::gameinterop::PawnObserver;
using modlock::test::MakeSchemaField;

// The bits a game build might give the qualities, unlike the current one's, so
// a value the code assumed would fail.
constexpr uint32_t kEnhanced = 4;
constexpr uint32_t kCorrupted = 512;

// kNoTier is the tier such a build might give an item without one.
constexpr unsigned char kNoTier = 9;

// The offsets the schema below declares in an item's definition.
constexpr size_t kUpgrades = 48;
constexpr size_t kCorruptedInfo = 80;
constexpr size_t kCorruptedModifiers = kCorruptedInfo + 32;
constexpr size_t kComponents = 136;
constexpr size_t kChristmasTier = 160;
constexpr size_t kItemSize = 256;

constexpr int32_t kScope = 5;

// QualitySchema declares what the qualities read, with enhanced as the
// name of the first bit.
struct QualitySchema : modlock::test::FakeSchemaSystem {
  explicit QualitySchema(const char* enhanced = "ABILITY_UPGRADE_BIT_TIER_1") {
    bits = {{.name = enhanced, .value = kEnhanced},
            {.name = "ABILITY_UPGRADE_BIT_CORRUPTED", .value = kCorrupted}};
    enums.push_back(schema::EnumInfo{
        .name = "AbilityUpgradeBits_t",
        .size = 2,
        .enumerator_count = static_cast<uint16_t>(bits.size()),
        .enumerators = bits.data(),
    });
    enums.push_back(schema::EnumInfo{
        .name = "EModTier_t",
        .size = 1,
        .enumerator_count = static_cast<uint16_t>(tiers.size()),
        .enumerators = tiers.data(),
    });
    ability = {MakeSchemaField("m_vecAbilityUpgrades", type, kUpgrades)};
    item = {MakeSchemaField("m_CorruptedItemInfo", type, kCorruptedInfo),
            MakeSchemaField("m_vecComponentItems", type, kComponents),
            MakeSchemaField("m_eChristmasBrokerTier", type, kChristmasTier)};
    corrupted = {
        MakeSchemaField("m_Upgrade", type, 8),
        MakeSchemaField("m_vecIntrinsicModifiers", type, kCorruptedModifiers - kCorruptedInfo)};
    upgrade = {MakeSchemaField("m_vecPropertyUpgrades", type, 0)};
    Declare("CitadelAbilityVData", ability);
    Declare("CitadelItemVData", item);
    Declare("CorruptedItemInfo_t", corrupted);
    Declare("AbilityUpgrade_t", upgrade);
    Seal();
  }

  void Declare(const char* name, const std::vector<schema::Field>& fields) {
    classes.push_back(schema::ClassInfo{.name = name,
                                        .size = kItemSize,
                                        .field_count = static_cast<uint16_t>(fields.size()),
                                        .fields = fields.data()});
  }

  schema::DeclaredType type{.name = "opaque"};
  std::vector<schema::Enumerator> bits;
  std::vector<schema::Enumerator> tiers{{.name = "EModTier_Invalid", .value = kNoTier}};
  std::vector<schema::Field> ability, item, corrupted, upgrade;
};

// Component names an item's component, as the game's CSubclassName does.
struct Component {
  const char* name;
  uint32_t id;
};

// Item is one item's definition as the engine's registry holds it.
struct Item {
  Item(std::string item_name, ItemQuality offered, std::vector<Component> parts)
      : name(std::move(item_name)), components(std::move(parts)) {
    const char* text = name.c_str();
    std::memcpy(bytes.data() + 8, &kScope, sizeof(kScope));
    std::memcpy(bytes.data() + 16, &text, sizeof(text));
    Put(kUpgrades, offered.enhanced ? 1 : 0, bytes.data());
    Put(kCorruptedInfo + 8, offered.corrupted ? 1 : 0, bytes.data());
    bytes[kChristmasTier] = kNoTier;
    Put(kComponents, components.size(), components.data());
  }

  void Put(size_t offset, size_t count, const void* data) {
    const modlock::gameinterop::UtlVector<const unsigned char> list{
        .count = static_cast<int32_t>(count),
        .data = static_cast<const unsigned char*>(data),
        .capacity = static_cast<uint32_t>(count)};
    std::memcpy(bytes.data() + offset, &list, sizeof(list));
  }

  std::string name;
  std::vector<Component> components;
  alignas(8) std::array<unsigned char, kItemSize> bytes{};
};

constexpr uint32_t kHealth = 1;
constexpr uint32_t kSlippers = 2;
constexpr uint32_t kFortitude = 3;
constexpr uint32_t kColossus = 4;

// Items are the shop's: Colossus is built from Fortitude, which is built from
// Health. Only the bigger two have a corrupted version.
std::map<uint32_t, Item>& Items() {
  static std::map<uint32_t, Item> items;
  if (items.empty()) {
    items.try_emplace(kHealth, "upgrade_health", ItemQuality{.enhanced = true},
                      std::vector<Component>{});
    items.try_emplace(kSlippers, "upgrade_slippers", ItemQuality{}, std::vector<Component>{});
    items.try_emplace(kFortitude, "upgrade_fortitude",
                      ItemQuality{.enhanced = true, .corrupted = true},
                      std::vector<Component>{{"upgrade_health", kHealth}});
    items.try_emplace(kColossus, "upgrade_colossus", ItemQuality{.corrupted = true},
                      std::vector<Component>{{"upgrade_fortitude", kFortitude}});
  }
  return items;
}

void* Lookup(int32_t, uint32_t id) {
  const auto item = Items().find(id);
  return item == Items().end() ? nullptr : item->second.bytes.data();
}

// Held is an item a hero holds under handle, trained and with bits.
PawnObserver::Ability Held(uint32_t handle, uint32_t id, uint32_t bits = 0) {
  return {.handle = handle,
          .subclass_id = id,
          .slot = 24,
          .upgrade_info = PackUpgradeInfo(7, 1 | bits)};
}

class ItemQualitiesTest : public testing::Test {
 protected:
  void SetUp() override {
    auto resolved = ItemQualities::Resolve(&schema_.system);
    ASSERT_TRUE(resolved) << resolved.error();
    qualities_ = *resolved;
  }

  QualitySchema schema_;
  ItemQualities qualities_;
  AbilityDefinitions definitions_{Lookup, kScope};
};

TEST_F(ItemQualitiesTest, ChangesOnlyTheQualityBits) {
  // Each quality is one bit of the game's, and an item can have both.
  constexpr uint32_t kOther = 0b1001;
  EXPECT_EQ(qualities_.With(kOther, {.enhanced = true}), kOther | kEnhanced);
  EXPECT_EQ(qualities_.With(kOther | kEnhanced, {.corrupted = true}), kOther | kCorrupted);
  EXPECT_EQ(qualities_.With(kOther | kEnhanced | kCorrupted, {}), kOther);

  // Reading gives back what was set.
  for (const auto& quality :
       {ItemQuality{}, ItemQuality{.enhanced = true}, ItemQuality{.corrupted = true},
        ItemQuality{.enhanced = true, .corrupted = true}}) {
    EXPECT_EQ(qualities_.Of(qualities_.With(kOther, quality)), quality);
  }
}

TEST_F(ItemQualitiesTest, OffersTheVersionsTheGameHas) {
  const auto offered = [this](uint32_t id) {
    return *qualities_.Offered(*definitions_.Find(id));
  };
  EXPECT_EQ(offered(kHealth), (ItemQuality{.enhanced = true}));
  EXPECT_EQ(offered(kSlippers), ItemQuality{});
  EXPECT_EQ(offered(kFortitude), (ItemQuality{.enhanced = true, .corrupted = true}));

  // Corruption can add a modifier instead of a bonus, and the game corrupts
  // any item with a Christmas tier.
  Item modifier("upgrade_modifier", {}, {});
  modifier.Put(kCorruptedModifiers, 1, modifier.bytes.data());
  Item christmas("upgrade_christmas", {}, {});
  christmas.bytes[kChristmasTier] = 2;
  for (auto* item : {&modifier, &christmas}) {
    EXPECT_EQ(*qualities_.Offered({.name = item->name,
                                   .disabled = false,
                                   .native_definition_pointer = item->bytes.data()}),
              (ItemQuality{.corrupted = true}));
  }
}

TEST_F(ItemQualitiesTest, CarriesTheQualityOfUsedComponents) {
  // The component leaves as the item built from it arrives.
  const auto built = Held(20, kFortitude);
  const std::vector before{Held(10, kHealth, kEnhanced), Held(11, kSlippers, kCorrupted)};
  const std::vector after{before[1], built};
  EXPECT_EQ(*qualities_.Carried(built, before, after, definitions_),
            (ItemQuality{.enhanced = true}));

  // A component the hero still holds was not used.
  EXPECT_EQ(
      *qualities_.Carried(built, before, std::vector{before[0], before[1], built}, definitions_),
      ItemQuality{});

  // An item sold to make room is not a component.
  EXPECT_EQ(*qualities_.Carried(built, std::vector{before[1]}, std::vector{built}, definitions_),
            ItemQuality{});
}

TEST_F(ItemQualitiesTest, CarriesFromAComponentOfAComponentWhatTheItemOffers) {
  // The shop takes Health for Colossus when the hero lacks Fortitude. There is
  // no enhanced Colossus, so only the corruption stays.
  const auto built = Held(20, kColossus);
  const std::vector before{Held(10, kHealth, kEnhanced | kCorrupted)};
  EXPECT_EQ(*qualities_.Carried(built, before, std::vector{built}, definitions_),
            (ItemQuality{.corrupted = true}));
}

TEST(ItemQualities, ARenamedBitLeavesThemUnresolved) {
  QualitySchema schema("ABILITY_UPGRADE_BIT_RENAMED");
  EXPECT_FALSE(ItemQualities::Resolve(&schema.system));
}

}  // namespace
