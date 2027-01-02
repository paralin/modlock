// Contract tests for a mod's interface trees: changes apply in order, a change
// that breaks a limit leaves the tree as it was, style sheets stay inside the
// mod's addon, only a shown button takes presses, and only a value a shown
// input can hold reaches the mod. A departed player's slot takes only a reset.
#include "wasm/ui/ui.h"

#include <cstdint>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"
#include "tests/wasm/ui/ui_fixture.h"

namespace ui_test {

namespace {

TEST(UiTrees, TracksButtons) {
  // A button is tracked per slot.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, Set("ready", modlock::wasm::ui::KIND_BUTTON)));
  ASSERT_TRUE(trees.Apply(3, Set("score", modlock::wasm::ui::KIND_LABEL)));
  EXPECT_TRUE(trees.IsButton(3, "ready"));
  EXPECT_FALSE(trees.IsButton(3, "score"));
  EXPECT_FALSE(trees.IsButton(4, "ready"));

  // Removing and resetting both take the button away.
  Change removed;
  removed.add_removed("ready");
  ASSERT_TRUE(trees.Apply(3, removed));
  EXPECT_FALSE(trees.IsButton(3, "ready"));
  ASSERT_TRUE(trees.Apply(3, Set("ready", modlock::wasm::ui::KIND_BUTTON)));
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL, true)));
  EXPECT_FALSE(trees.IsButton(3, "ready"));
}

TEST(UiTrees, TakesGameActionsOnlyWhileTheRootFollowsThem) {
  // A root that follows nothing takes no game action.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL)));
  EXPECT_FALSE(trees.GameAction(3, "1 1"));

  // A root that follows the scoreboard takes each phase of it.
  auto follows = Set("", modlock::wasm::ui::KIND_PANEL);
  follows.mutable_set(0)->add_game_actions(modlock::wasm::ui::GAME_ACTION_SCOREBOARD);
  ASSERT_TRUE(trees.Apply(3, follows));
  auto pressed = trees.GameAction(3, "1 1");
  ASSERT_TRUE(pressed) << pressed.error();
  EXPECT_EQ(pressed->player(), 3);
  EXPECT_EQ(pressed->action(), modlock::wasm::ui::GAME_ACTION_SCOREBOARD);
  EXPECT_EQ(pressed->phase(), modlock::wasm::ui::ACTION_PHASE_PRESSED);
  EXPECT_EQ(trees.GameAction(3, "1 3")->phase(), modlock::wasm::ui::ACTION_PHASE_CANCELLED);

  // An unknown action or phase, another player and a malformed line are refused.
  for (const char* line : {"2 1", "1 0", "1 4", "1", "1 1 1", "a 1", "1 -1", ""}) {
    EXPECT_FALSE(trees.GameAction(3, line)) << line;
  }
  EXPECT_FALSE(trees.GameAction(4, "1 1"));

  // A child's list does not count, and a root that stops following takes none.
  auto child = Set("panel", modlock::wasm::ui::KIND_PANEL);
  child.mutable_set(0)->add_game_actions(modlock::wasm::ui::GAME_ACTION_SCOREBOARD);
  ASSERT_TRUE(trees.Apply(4, Set("", modlock::wasm::ui::KIND_PANEL)));
  ASSERT_TRUE(trees.Apply(4, child));
  EXPECT_FALSE(trees.GameAction(4, "1 1"));
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL)));
  EXPECT_FALSE(trees.GameAction(3, "1 2"));
}

TEST(UiTrees, TakesOverlaysOnlyWhileTheRootFollowsThem) {
  // A root that does not follow overlays takes none.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL)));
  EXPECT_FALSE(trees.Overlay(3, "1"));

  // A root that follows them takes each overlay, none included.
  auto follows = Set("", modlock::wasm::ui::KIND_PANEL);
  follows.mutable_set(0)->set_follows_overlay(true);
  ASSERT_TRUE(trees.Apply(3, follows));
  auto chat = trees.Overlay(3, "1");
  ASSERT_TRUE(chat) << chat.error();
  EXPECT_EQ(chat->player(), 3);
  EXPECT_EQ(chat->overlay(), modlock::wasm::ui::OVERLAY_CHAT);
  EXPECT_EQ(trees.Overlay(3, "0")->overlay(), modlock::wasm::ui::OVERLAY_NONE);
  EXPECT_EQ(trees.Overlay(3, "6")->overlay(), modlock::wasm::ui::OVERLAY_ESCAPE_MENU);

  // An unknown overlay, another player and a malformed line are refused.
  for (const char* line : {"7", "-1", "1 1", "a", ""}) {
    EXPECT_FALSE(trees.Overlay(3, line)) << line;
  }
  EXPECT_FALSE(trees.Overlay(4, "1"));

  // A child's flag does not count, and a root that stops following takes none.
  auto child = Set("panel", modlock::wasm::ui::KIND_PANEL);
  child.mutable_set(0)->set_follows_overlay(true);
  ASSERT_TRUE(trees.Apply(4, Set("", modlock::wasm::ui::KIND_PANEL)));
  ASSERT_TRUE(trees.Apply(4, child));
  EXPECT_FALSE(trees.Overlay(4, "1"));
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL)));
  EXPECT_FALSE(trees.Overlay(3, "1"));
}

// Measured returns the bounds event reports for name, or empty bounds.
modlock::wasm::ui::Bounds Measured(const modlock::wasm::ui::UiPlacementEvent& event,
                                   std::string_view name) {
  for (const auto& each : event.measured()) {
    if (each.name() == name) {
      return each.bounds();
    }
  }
  return {};
}

TEST(UiTrees, MergesEachPlacementReportIntoTheWholePlacement) {
  // A root that does not follow placement takes no report.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL)));
  EXPECT_FALSE(trees.Placement(3, "2520 1080 300 0 1920 1080"));

  // A following root with two measured nodes takes the screen, the HUD and
  // both boxes.
  auto follows = Set("", modlock::wasm::ui::KIND_PANEL);
  follows.mutable_set(0)->set_follows_placement(true);
  auto* preview = follows.add_set();
  preview->set_id("preview");
  preview->set_measure("preview");
  auto* bar = follows.add_set();
  bar->set_id("bar");
  bar->set_measure("bar");
  ASSERT_TRUE(trees.Apply(3, follows));
  auto first = trees.Placement(3, "2520 1080 300 0 1920 1080 preview 10 20 300 200 bar 0 -5 40 8");
  ASSERT_TRUE(first) << first.error();
  EXPECT_EQ(first->player(), 3);
  EXPECT_EQ(first->screen().width(), 2520);
  EXPECT_EQ(first->hud().x(), 300);
  EXPECT_EQ(Measured(*first, "bar").y(), -5);

  // A report of one change still holds the other box, and a name the tree
  // does not measure is left out.
  auto second = trees.Placement(3, "2520 1080 300 0 1920 1080 preview 12 20 300 200 other 1 1 1 1");
  ASSERT_TRUE(second) << second.error();
  EXPECT_EQ(second->measured().size(), 2U);
  EXPECT_EQ(Measured(*second, "preview").x(), 12);
  EXPECT_EQ(Measured(*second, "bar").width(), 40);

  // Once the tree drops a measured node, its box leaves the placement.
  modlock::wasm::ui::Change removed;
  removed.add_removed("bar");
  ASSERT_TRUE(trees.Apply(3, removed));
  auto third = trees.Placement(3, "2560 1080 0 0 2560 1080");
  ASSERT_TRUE(third) << third.error();
  EXPECT_EQ(third->measured().size(), 1U);
  EXPECT_EQ(third->measured(0).name(), "preview");

  // A malformed report, a negative size and another player are refused.
  for (const char* line : {"", "2520 1080", "2520 1080 0 0 1920", "2520 1080 0 0 -1 1080",
                           "2520 1080 0 0 1920 1080 preview 1 1 1", "a 1080 0 0 1920 1080",
                           "2520  1080 0 0 1920 1080"}) {
    EXPECT_FALSE(trees.Placement(3, line)) << line;
  }
  EXPECT_FALSE(trees.Placement(4, "2520 1080 300 0 1920 1080"));

  // A measure name is a word of at most 64 bytes.
  auto bad = Set("odd", modlock::wasm::ui::KIND_PANEL);
  bad.mutable_set(0)->set_measure("has space");
  EXPECT_FALSE(trees.Apply(3, bad));
}

TEST(UiTrees, TakesAbilityBarPressesOnlyWhileTheRootAsks) {
  // A root without the ask takes no bar press, even with a button of that id.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL)));
  ASSERT_TRUE(trees.Apply(3, Set("ability:0", modlock::wasm::ui::KIND_BUTTON)));
  EXPECT_FALSE(trees.IsButton(3, "ability:0"));

  // A root that asks takes a press on each of the four slots and nothing else.
  auto asks = Set("", modlock::wasm::ui::KIND_PANEL);
  asks.mutable_set(0)->set_ability_bar_presses(true);
  ASSERT_TRUE(trees.Apply(3, asks));
  for (const char* node : {"ability:0", "ability:1", "ability:2", "ability:3"}) {
    EXPECT_TRUE(trees.IsButton(3, node)) << node;
  }
  for (const char* node : {"ability:4", "ability:", "ability:00", "ability:a"}) {
    EXPECT_FALSE(trees.IsButton(3, node)) << node;
  }
  EXPECT_FALSE(trees.IsButton(4, "ability:0"));

  // Only the root's ask counts, and a root that stops asking takes none.
  auto child = Set("panel", modlock::wasm::ui::KIND_PANEL);
  child.mutable_set(0)->set_ability_bar_presses(true);
  ASSERT_TRUE(trees.Apply(4, Set("", modlock::wasm::ui::KIND_PANEL)));
  ASSERT_TRUE(trees.Apply(4, child));
  EXPECT_FALSE(trees.IsButton(4, "ability:0"));
  ASSERT_TRUE(trees.Apply(3, Set("", modlock::wasm::ui::KIND_PANEL)));
  EXPECT_FALSE(trees.IsButton(3, "ability:0"));
}

TEST(UiTrees, ChecksTheAbilityDisplay) {
  // A row of four abilities with pictures from the game's content is drawn.
  UiTrees trees;
  auto shown = Set("", modlock::wasm::ui::KIND_PANEL);
  auto* row = shown.mutable_set(0)->add_ability_display();
  row->set_player(5);
  row->set_name("Player One");
  row->set_hero("hero_atlas");
  for (int slot = 0; slot < 4; ++slot) {
    auto* ability = row->add_abilities();
    ability->set_ability(7);
    ability->set_image("file://{images}/hud/abilities/bull_drain.psd");
    ability->set_upgrades(0b11);
  }
  EXPECT_TRUE(trees.Apply(3, shown));

  // A fifth ability, a picture from the web, a slot past the players or a hero
  // that is not a word is refused.
  auto fifth = shown;
  fifth.mutable_set(0)->mutable_ability_display(0)->add_abilities();
  EXPECT_FALSE(trees.Apply(3, fifth));
  auto web = shown;
  web.mutable_set(0)->mutable_ability_display(0)->mutable_abilities(1)->set_image(
      "https://example.com/a.png");
  EXPECT_FALSE(trees.Apply(3, web));
  auto slot = shown;
  slot.mutable_set(0)->mutable_ability_display(0)->set_player(64);
  EXPECT_FALSE(trees.Apply(3, slot));
  auto hero = shown;
  hero.mutable_set(0)->mutable_ability_display(0)->set_hero("hero atlas");
  EXPECT_FALSE(trees.Apply(3, hero));
  auto name = shown;
  name.mutable_set(0)->mutable_ability_display(0)->set_name(std::string(129, 'a'));
  EXPECT_FALSE(trees.Apply(3, name));

  // A slot that shows the game's own takes no picture; a bot's row no name.
  auto plain = shown;
  plain.mutable_set(0)->mutable_ability_display(0)->mutable_abilities(2)->clear_image();
  plain.mutable_set(0)->mutable_ability_display(0)->clear_name();
  EXPECT_TRUE(trees.Apply(3, plain));
}

TEST(UiTrees, ChecksHudOverrides) {
  // Valid minimap markers, top bar overrides, unsecured souls and item
  // overrides are accepted.
  UiTrees trees;
  auto valid = Set("", modlock::wasm::ui::KIND_PANEL);
  auto* root = valid.mutable_set(0);
  auto* marker = root->add_minimap_markers();
  marker->set_id("objective.1");
  marker->set_x(1024);
  marker->set_y(-2048);
  marker->set_image("file://{images}/hud/minimap/urn.psd");
  marker->set_color(0xffaa00ffU);
  marker->set_size(28);
  marker->set_z_index(10);
  auto* bounds = root->mutable_minimap_bounds();
  bounds->set_min_x(-10752);
  bounds->set_min_y(-10752);
  bounds->set_max_x(10752);
  bounds->set_max_y(10752);
  auto* row = root->add_top_bar_display();
  row->set_player(2);
  row->set_name("Player One");
  row->set_hero("hero_atlas");
  row->set_portrait("file://{images}/{addon}/admin.png");
  auto* badge = row->mutable_badge();
  badge->set_image("file://{images}/{addon}/crown.png");
  badge->set_color(0xffd24affU);
  badge->set_text("VIP");
  badge->set_size(18);
  auto* extra_badge = row->add_badges();
  extra_badge->set_color(0xff3322ffU);
  extra_badge->set_text("HUNTED");
  extra_badge->set_size(18);
  root->set_unsecured_souls(1250);
  auto* item = root->add_item_display();
  item->set_item("upgrade_ability_power_shard");
  item->set_css_class("powerShard");
  item->set_image("file://{images}/{addon}/relic.png");
  item->set_name("Relic");
  item->set_description("Activates a custom mod effect.");
  item->set_hide_tier(true);
  item->set_hide_price(true);
  EXPECT_TRUE(trees.Apply(3, valid));

  // More than 4 badges on one top bar row are refused.
  auto too_many_badges = valid;
  for (int i = 0; i < 3; ++i) {
    too_many_badges.mutable_set(0)->mutable_top_bar_display(0)->add_badges()->set_text("X");
  }
  EXPECT_FALSE(trees.Apply(3, too_many_badges));

  // Invalid marker ids, web image URLs, duplicate marker ids, inverted bounds,
  // negative unsecured souls and bad item names or css classes are refused.
  auto bad_marker_id = valid;
  bad_marker_id.mutable_set(0)->mutable_minimap_markers(0)->set_id("a;b");
  EXPECT_FALSE(trees.Apply(3, bad_marker_id));

  auto dup_marker = valid;
  *dup_marker.mutable_set(0)->add_minimap_markers() = valid.set(0).minimap_markers(0);
  EXPECT_FALSE(trees.Apply(3, dup_marker));

  auto web_marker = valid;
  web_marker.mutable_set(0)->mutable_minimap_markers(0)->set_image("https://example.com/m.png");
  EXPECT_FALSE(trees.Apply(3, web_marker));

  auto bad_bounds = valid;
  bad_bounds.mutable_set(0)->mutable_minimap_bounds()->set_max_x(-10752);
  EXPECT_FALSE(trees.Apply(3, bad_bounds));

  auto bad_slot = valid;
  bad_slot.mutable_set(0)->mutable_top_bar_display(0)->set_player(64);
  EXPECT_FALSE(trees.Apply(3, bad_slot));

  auto bad_badge_text = valid;
  bad_badge_text.mutable_set(0)->mutable_top_bar_display(0)->mutable_badge()->set_text(
      std::string(33, 'x'));
  EXPECT_FALSE(trees.Apply(3, bad_badge_text));

  auto negative_souls = valid;
  negative_souls.mutable_set(0)->set_unsecured_souls(-1);
  EXPECT_FALSE(trees.Apply(3, negative_souls));

  auto bad_item = valid;
  bad_item.mutable_set(0)->mutable_item_display(0)->set_item("bad item");
  EXPECT_FALSE(trees.Apply(3, bad_item));

  auto bad_css = valid;
  bad_css.mutable_set(0)->mutable_item_display(0)->set_css_class("bad class");
  EXPECT_FALSE(trees.Apply(3, bad_css));

  auto web_item = valid;
  web_item.mutable_set(0)->mutable_item_display(0)->set_image("https://example.com/i.png");
  EXPECT_FALSE(trees.Apply(3, web_item));
}

TEST(UiTrees, RefusesWhatCannotBeDrawn) {
  // Track a button.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(0, Set("ready", modlock::wasm::ui::KIND_BUTTON)));

  // Images come only from the game, and ids and slots are bounded.
  auto web = Set("logo", modlock::wasm::ui::KIND_IMAGE);
  web.mutable_set(0)->set_image("https://example.com/logo.png");
  EXPECT_FALSE(trees.Apply(0, web));
  web.mutable_set(0)->set_image("file://{images}/heroes/wraith_card.psd");
  EXPECT_TRUE(trees.Apply(0, web));
  EXPECT_FALSE(trees.Apply(0, Set(std::string(65, 'x'), modlock::wasm::ui::KIND_PANEL)));
  EXPECT_FALSE(trees.Apply(64, Set("ready", modlock::wasm::ui::KIND_BUTTON)));

  // A press writes an id into a console command, so an id is a word that may
  // hold '-', '.' and ':' and nothing that starts another command.
  for (const char* id : {"a b", "a;quit", "a\nquit", "a\"b", "a/b"}) {
    EXPECT_FALSE(trees.Apply(0, Set(id, modlock::wasm::ui::KIND_BUTTON))) << id;
  }
  EXPECT_TRUE(trees.Apply(0, Set("route:scores.v2", modlock::wasm::ui::KIND_BUTTON)));

  // A layout names an .xml file inside the mod's addon and nothing outside it.
  auto layout = Set("inventory", modlock::wasm::ui::KIND_LAYOUT);
  for (const char* path : {"", "inventory.js", "../hyperline/session.xml", "a//b.xml", "a b.xml"}) {
    layout.mutable_set(0)->set_layout(path);
    EXPECT_FALSE(trees.Apply(0, layout)) << path;
  }
  layout.mutable_set(0)->set_layout("menus/inventory.xml");
  EXPECT_TRUE(trees.Apply(0, layout));
  layout.mutable_set(0)->set_data(std::string(8193, 'x'));
  EXPECT_FALSE(trees.Apply(0, layout));

  // A style sheet names a .css file inside the addon, and a class is a word.
  auto styled = Set("", modlock::wasm::ui::KIND_PANEL);
  for (const char* path : {"hud.xml", "../hyperline/hud.css", "a//b.css"}) {
    styled.mutable_set(0)->clear_sheets();
    styled.mutable_set(0)->add_sheets(path);
    EXPECT_FALSE(trees.Apply(0, styled)) << path;
  }
  styled.mutable_set(0)->clear_sheets();
  styled.mutable_set(0)->add_sheets("mymod/hud.css");
  styled.mutable_set(0)->add_classes("Board-gold");
  EXPECT_TRUE(trees.Apply(0, styled));
  styled.mutable_set(0)->add_classes("a b");
  EXPECT_FALSE(trees.Apply(0, styled));

  // A change that grows the tree past its bound applies none of its nodes.
  Change large;
  large.set_reset(true);
  for (int i = 0; i <= 512; ++i) {
    large.add_set()->set_id(std::to_string(i));
  }
  EXPECT_FALSE(trees.Apply(0, large));
  EXPECT_TRUE(trees.IsButton(0, "ready"));
}

TEST(UiTrees, ChecksTimelines) {
  // A timeline whose steps name a measure, classes and a sound runs.
  UiTrees trees;
  auto timed = Set("", modlock::wasm::ui::KIND_PANEL, true);
  auto* timeline = timed.mutable_set(0)->add_timelines();
  timeline->set_id("intro.v2");
  timeline->set_run(1);
  timeline->set_clock(modlock::wasm::ui::TIMELINE_CLOCK_GAME);
  auto* step = timeline->add_steps();
  step->set_at(1.5);
  step->set_measure("banner");
  step->add_classes("Shown");
  step->set_sound("UI.Gong");
  ASSERT_TRUE(trees.Apply(0, timed));

  // A step past 60 seconds, a negative length, a measure that is no word, an
  // unknown clock, a shared id and too many steps are refused.
  const auto refused = [&](auto&& edit) {
    auto change = timed;
    edit(*change.mutable_set(0)->mutable_timelines(0));
    return !trees.Apply(0, change);
  };
  using modlock::wasm::ui::Timeline;
  EXPECT_TRUE(refused([](Timeline& t) { t.mutable_steps(0)->set_at(61); }));
  EXPECT_TRUE(refused([](Timeline& t) { t.mutable_steps(0)->set_at(-1); }));
  EXPECT_TRUE(refused([](Timeline& t) { t.mutable_steps(0)->set_seconds(-1); }));
  EXPECT_TRUE(refused([](Timeline& t) { t.mutable_steps(0)->set_measure("a b"); }));
  EXPECT_TRUE(refused([](Timeline& t) { t.mutable_steps(0)->add_classes("a;b"); }));
  EXPECT_TRUE(
      refused([](Timeline& t) { t.set_clock(static_cast<modlock::wasm::ui::TimelineClock>(7)); }));
  EXPECT_TRUE(refused([](Timeline& t) { t.set_id("a;quit"); }));
  EXPECT_TRUE(refused([](Timeline& t) {
    for (int i = 0; i < 64; ++i) {
      t.add_steps();
    }
  }));
  auto twice = timed;
  *twice.mutable_set(0)->add_timelines() = timed.set(0).timelines(0);
  EXPECT_FALSE(trees.Apply(0, twice));
}

TEST(UiTrees, ChecksInputs) {
  // Show an entry, a slider, a toggle and a dropdown.
  UiTrees trees;
  Change change;
  auto add = [&](const char* id) {
    auto* node = change.add_set();
    node->set_id(id);
    node->set_kind(modlock::wasm::ui::KIND_INPUT);
    return node;
  };
  add("name")->mutable_text_entry()->set_max_length(4);
  auto* slider = add("volume")->mutable_slider();
  slider->set_min(0);
  slider->set_max(10);
  slider->set_step(2.5F);
  slider->set_wheel(true);
  add("ready")->mutable_toggle();
  auto* team = add("team")->mutable_dropdown();
  team->add_options("Red");
  team->add_options("Blue");
  ASSERT_TRUE(trees.Apply(0, change));

  // Text arrives in base64url, losing control characters and what passes
  // the entry's length; malformed text is refused.
  EXPECT_EQ(trees.Input(0, "name", "SGkK8J-Ygg")->text(), "Hi\xf0\x9f\x98\x82");
  EXPECT_EQ(trees.Input(0, "name", "YWJjZGVm")->text(), "abcd");
  EXPECT_FALSE(trees.Input(0, "name", "wA"));
  EXPECT_FALSE(trees.Input(0, "name", "a b"));

  // A slider's number is clamped and snapped, and a dropdown's index and a
  // toggle's state must be ones the control holds.
  EXPECT_FLOAT_EQ(trees.Input(0, "volume", "6.1")->number(), 5);
  EXPECT_FLOAT_EQ(trees.Input(0, "volume", "99")->number(), 10);
  EXPECT_FALSE(trees.Input(0, "volume", "nan"));
  EXPECT_TRUE(trees.Input(0, "ready", "1")->on());
  EXPECT_FALSE(trees.Input(0, "ready", "yes"));
  EXPECT_EQ(trees.Input(0, "team", "1")->choice(), 1U);
  EXPECT_FALSE(trees.Input(0, "team", "2"));

  // Wheel input has a bounded anchor and never becomes a seek or another control's edit.
  const auto wheel = trees.Input(0, "volume", "wheel:-1:0.25");
  ASSERT_TRUE(wheel);
  EXPECT_FLOAT_EQ(wheel->wheel().delta(), -1);
  EXPECT_FLOAT_EQ(wheel->wheel().fraction(), 0.25F);
  EXPECT_FLOAT_EQ(trees.Input(0, "volume", "wheel:1:9")->wheel().fraction(), 1);
  EXPECT_FALSE(trees.Input(0, "volume", "wheel:2:0.5"));
  EXPECT_FALSE(trees.Input(0, "volume", "wheel:1:nan"));
  EXPECT_FALSE(trees.Input(0, "volume", "wheel:1:0.5:0"));
  EXPECT_FALSE(trees.Input(0, "name", "wheel:1:0.5"));
  EXPECT_FALSE(trees.Input(1, "volume", "wheel:1:0.5"));
  auto opted_out = Set("volume", modlock::wasm::ui::KIND_INPUT);
  opted_out.mutable_set(0)->mutable_slider();
  ASSERT_TRUE(trees.Apply(0, opted_out));
  EXPECT_FALSE(trees.Input(0, "volume", "wheel:1:0.5"));
  opted_out.mutable_set(0)->mutable_slider()->set_wheel(true);
  opted_out.mutable_set(0)->set_disabled(true);
  ASSERT_TRUE(trees.Apply(0, opted_out));
  EXPECT_FALSE(trees.Input(0, "volume", "wheel:1:0.5"));

  // A range names the handle each hold takes, and a release carries every
  // handle's value, clamped and snapped, in order.
  auto delay = Set("delay", modlock::wasm::ui::KIND_INPUT);
  auto* range = delay.mutable_set(0)->mutable_range();
  range->set_max(1);
  range->set_step(0.25F);
  for (const auto* name : {"min", "favored", "max"}) {
    range->add_handles()->set_name(name);
  }
  ASSERT_TRUE(trees.Apply(0, delay));
  const auto grabbed = trees.Input(0, "delay", "range:1:favored");
  ASSERT_TRUE(grabbed);
  EXPECT_EQ(grabbed->range().phase(), modlock::wasm::ui::ACTION_PHASE_PRESSED);
  EXPECT_EQ(grabbed->range().handle(), "favored");
  EXPECT_TRUE(grabbed->range().values().empty());
  const auto released = trees.Input(0, "delay", "range:2:favored:-1,0.3,9");
  ASSERT_TRUE(released);
  EXPECT_EQ(released->range().phase(), modlock::wasm::ui::ACTION_PHASE_RELEASED);
  ASSERT_EQ(released->range().values_size(), 3);
  EXPECT_FLOAT_EQ(released->range().values(0), 0);
  EXPECT_FLOAT_EQ(released->range().values(1), 0.25F);
  EXPECT_FLOAT_EQ(released->range().values(2), 1);
  EXPECT_EQ(trees.Input(0, "delay", "range:3:max")->range().phase(),
            modlock::wasm::ui::ACTION_PHASE_CANCELLED);
  const auto moved = trees.Input(0, "delay", "range:4:max:0,0.6,2");
  ASSERT_TRUE(moved);
  EXPECT_EQ(moved->range().phase(), modlock::wasm::ui::ACTION_PHASE_MOVED);
  ASSERT_EQ(moved->range().values_size(), 3);
  EXPECT_FLOAT_EQ(moved->range().values(1), 0.5F);
  EXPECT_FLOAT_EQ(moved->range().values(2), 1);

  // A move or a release out of order, short of a value, past the handles or
  // with a number that is not finite is refused, as are a stale handle, a
  // press with values, an unknown phase and a slider's or a wheel's value.
  EXPECT_FALSE(trees.Input(0, "delay", "range:2:min:0.5,0.25,1"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:2:min:0,0.5"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:2:min:0,0.5,1,1"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:2:min:0,nan,1"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:2:min"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:1:mid"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:1:min:0,0.5,1"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:4:min"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:4:min:0.5,0.25,1"));
  EXPECT_FALSE(trees.Input(0, "delay", "range:5:min"));
  EXPECT_FALSE(trees.Input(0, "delay", "0.5"));
  EXPECT_FALSE(trees.Input(0, "delay", "wheel:1:0.5"));
  EXPECT_FALSE(trees.Input(0, "volume", "range:1:min"));

  // A range draws one to eight handles with distinct names.
  range->add_handles()->set_name("max");
  EXPECT_FALSE(trees.Apply(0, delay));
  range->mutable_handles(3)->set_name("a b");
  EXPECT_FALSE(trees.Apply(0, delay));
  range->clear_handles();
  EXPECT_FALSE(trees.Apply(0, delay));

  // Another slot, a node that is no input and a disabled input take nothing.
  EXPECT_FALSE(trees.Input(1, "ready", "1"));
  ASSERT_TRUE(trees.Apply(0, Set("ready", modlock::wasm::ui::KIND_BUTTON)));
  EXPECT_FALSE(trees.Input(0, "ready", "1"));
  auto disabled = Set("ready", modlock::wasm::ui::KIND_INPUT);
  disabled.mutable_set(0)->mutable_toggle();
  disabled.mutable_set(0)->set_disabled(true);
  ASSERT_TRUE(trees.Apply(0, disabled));
  EXPECT_FALSE(trees.Input(0, "ready", "1"));

  // An input needs a control, and a token is '#' then a word.
  EXPECT_FALSE(trees.Apply(0, Set("bare", modlock::wasm::ui::KIND_INPUT)));
  auto label = Set("hero", modlock::wasm::ui::KIND_LABEL);
  label.mutable_set(0)->set_token("#Citadel_HeroName_Haze");
  EXPECT_TRUE(trees.Apply(0, label));
  label.mutable_set(0)->set_token("#{s:x}");
  EXPECT_FALSE(trees.Apply(0, label));
}

TEST(UiTrees, ForgetsPlayers) {
  // Two players, and the first departs.
  UiTrees trees;
  ASSERT_TRUE(trees.Apply(1, Set("a", modlock::wasm::ui::KIND_BUTTON)));
  ASSERT_TRUE(trees.Apply(2, Set("b", modlock::wasm::ui::KIND_BUTTON)));
  EXPECT_TRUE(trees.Drop(1));
  EXPECT_FALSE(trees.Drop(1));

  // The departed slot takes only a reset, which ends the departure.
  EXPECT_FALSE(trees.Apply(1, Set("a", modlock::wasm::ui::KIND_BUTTON)));
  ASSERT_TRUE(trees.Apply(1, Set("a", modlock::wasm::ui::KIND_BUTTON, true)));
  ASSERT_TRUE(trees.Apply(1, Set("c", modlock::wasm::ui::KIND_LABEL)));
  EXPECT_TRUE(trees.Drop(1));
  EXPECT_EQ(trees.Clear(), std::vector<int32_t>{2});
  EXPECT_TRUE(trees.Clear().empty());
}

}  // namespace

}  // namespace ui_test
