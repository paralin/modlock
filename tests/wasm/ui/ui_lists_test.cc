// Contract tests for the lists a mod's interface trees show: the row template
// and the rows keep to their limits, and a player moves the window, the focus
// and the chosen row only of a list their tree shows.
#include <string>

#include "gtest/gtest.h"
#include "tests/wasm/ui/ui_fixture.h"
#include "wasm/ui/ui.h"

namespace ui_test {

namespace {

// ShowList returns a reset change that shows a list node named "scores",
// whose rows show a name label and a portrait from the field "hero".
Change ShowList() {
  auto change = Set("scores", modlock::wasm::ui::KIND_LIST, true);
  auto* list = change.mutable_set(0)->mutable_list();
  list->set_row_height(32);
  auto* row = list->add_row();
  row->set_kind(modlock::wasm::ui::KIND_PANEL);
  row->add_children("name");
  row->add_children("portrait");
  auto* name = list->add_row();
  name->set_id("name");
  name->set_kind(modlock::wasm::ui::KIND_LABEL);
  name->set_text("{name}");
  auto* portrait = list->add_row();
  portrait->set_id("portrait");
  portrait->set_kind(modlock::wasm::ui::KIND_IMAGE);
  portrait->set_image("{hero}");
  return change;
}

// AddRows makes change's list "scores" show the window of count rows keyed
// "row<first>" onward, out of total, each with fields fields of size bytes.
void AddRows(Change& change, int first, int count, int total, size_t size = 4, int fields = 1) {
  auto* list = change.mutable_set(0)->mutable_list();
  list->set_first(first);
  list->set_total(total);
  for (int i = first; i < first + count; ++i) {
    auto* row = list->add_rows();
    row->set_key("row" + std::to_string(i));
    (*row->mutable_fields())["name"] = std::string(size, 'n');
    for (int f = 1; f < fields; ++f) {
      (*row->mutable_fields())["f" + std::to_string(f)] = std::string(size, 'n');
    }
  }
}

// Row returns change's list's row at, for a test to spoil.
modlock::wasm::ui::Row& Row(Change& change, int at) {
  return *change.mutable_set(0)->mutable_list()->mutable_rows(at);
}

TEST(UiTrees, ChecksAListsTemplateAndRows) {
  // A list with a row template of panels, labels and images, one of them the
  // row's own panel, is drawn; its rows may name content images.
  UiTrees trees;
  auto shown = ShowList();
  AddRows(shown, 0, 2, 2);
  (*Row(shown, 0).mutable_fields())["hero"] = "file://{images}/heroes/haze.png";
  ASSERT_TRUE(trees.Apply(3, shown));

  // An image field from outside the game's content, a long or repeated key
  // and too many fields are refused.
  auto web = ShowList();
  AddRows(web, 0, 1, 1);
  (*Row(web, 0).mutable_fields())["hero"] = "https://example.com/x.png";
  EXPECT_FALSE(trees.Apply(3, web));
  auto key = ShowList();
  AddRows(key, 0, 1, 1);
  Row(key, 0).set_key(std::string(65, 'k'));
  EXPECT_FALSE(trees.Apply(3, key));
  auto twice = ShowList();
  AddRows(twice, 0, 2, 2);
  Row(twice, 1).set_key("row0");
  EXPECT_FALSE(trees.Apply(3, twice));
  auto fields = ShowList();
  AddRows(fields, 0, 1, 1, 1, 17);
  EXPECT_FALSE(trees.Apply(3, fields));

  // The window fits the list: at most kMaxWindow rows, ending by the total,
  // which is at most kMaxRows, with the focused row inside the list.
  auto wide = ShowList();
  AddRows(wide, 0, UiTrees::kMaxWindow + 1, 1000);
  EXPECT_FALSE(trees.Apply(3, wide));
  auto past = ShowList();
  AddRows(past, 10, 5, 12);
  EXPECT_FALSE(trees.Apply(3, past));
  auto huge = ShowList();
  AddRows(huge, 0, 1, UiTrees::kMaxRows + 1);
  EXPECT_FALSE(trees.Apply(3, huge));
  auto focused = ShowList();
  AddRows(focused, 0, 1, 5);
  focused.mutable_set(0)->mutable_list()->set_focus("row4");
  focused.mutable_set(0)->mutable_list()->set_focus_at(4);
  EXPECT_TRUE(trees.Apply(3, focused));
  focused.mutable_set(0)->mutable_list()->set_focus_at(5);
  EXPECT_FALSE(trees.Apply(3, focused));

  // A template without the row's own panel, with an input or with a child it
  // lacks is refused, as is a height of 0.
  auto rootless = ShowList();
  rootless.mutable_set(0)->mutable_list()->mutable_row(0)->set_id("row");
  EXPECT_FALSE(trees.Apply(3, rootless));
  auto input = ShowList();
  input.mutable_set(0)->mutable_list()->mutable_row(1)->set_kind(modlock::wasm::ui::KIND_BUTTON);
  EXPECT_FALSE(trees.Apply(3, input));
  auto stray = ShowList();
  stray.mutable_set(0)->mutable_list()->mutable_row(0)->add_children("gone");
  EXPECT_FALSE(trees.Apply(3, stray));
  auto flat = ShowList();
  flat.mutable_set(0)->mutable_list()->set_row_height(0);
  EXPECT_FALSE(trees.Apply(3, flat));
}

TEST(UiTrees, BoundsTheWindowsOfATreeTogether) {
  // One full window of large rows fits, and a second list of the same size
  // pushes the tree past kMaxListBytes. A row encodes to a little more than
  // its fields, so five 1000-byte fields over 256 rows is about 1.3 MB, and
  // two such windows are past the 2 MiB limit.
  UiTrees trees;
  auto first = ShowList();
  AddRows(first, 0, UiTrees::kMaxWindow, 20000, 1000, 5);
  ASSERT_TRUE(trees.Apply(3, first));
  auto second = ShowList();
  second.set_reset(false);
  second.mutable_set(0)->set_id("more");
  AddRows(second, 0, UiTrees::kMaxWindow, 20000, 1000, 5);
  EXPECT_FALSE(trees.Apply(3, second));

  // The refused change left the tree as it was, so a small second list fits.
  ASSERT_TRUE(trees.Window(3, "scores 0 50"));
  EXPECT_FALSE(trees.Window(3, "more 0 50"));
  auto small = ShowList();
  small.set_reset(false);
  small.mutable_set(0)->set_id("more");
  AddRows(small, 0, 10, 10);
  EXPECT_TRUE(trees.Apply(3, small));
}

TEST(UiTrees, TakesAWindowOnlyForAListTheTreeShows) {
  // A window names a shown list, its first row and at most kMaxWindow rows.
  UiTrees trees;
  EXPECT_FALSE(trees.Window(3, "scores 0 50"));
  ASSERT_TRUE(trees.Apply(3, ShowList()));
  auto window = trees.Window(3, "scores 120 64");
  ASSERT_TRUE(window) << window.error();
  EXPECT_EQ(window->player(), 3);
  EXPECT_EQ(window->node(), "scores");
  EXPECT_EQ(window->first(), 120u);
  EXPECT_EQ(window->count(), 64u);
  EXPECT_FALSE(trees.Window(3, "scores 0 257"));
  EXPECT_FALSE(trees.Window(3, "scores -1 5"));
  EXPECT_FALSE(trees.Window(3, "scores 5"));
  EXPECT_FALSE(trees.Window(4, "scores 0 5"));
  ASSERT_TRUE(trees.Apply(3, Set("scores", modlock::wasm::ui::KIND_LABEL, true)));
  EXPECT_FALSE(trees.Window(3, "scores 0 5"));
}

TEST(UiTrees, TakesTheFocusAndChosenRowOfAList) {
  // A window carries the focused row's key, of 1 to 64 bytes, in base64url.
  UiTrees trees;
  auto shown = ShowList();
  AddRows(shown, 0, 2, 2);
  ASSERT_TRUE(trees.Apply(3, shown));
  auto window = trees.Window(3, "scores 0 50 cm93MQ");
  ASSERT_TRUE(window) << window.error();
  EXPECT_EQ(window->focus(), "row1");
  EXPECT_EQ(trees.Window(3, "scores 0 50")->focus(), "");
  EXPECT_FALSE(trees.Window(3, "scores 0 50 !"));
  EXPECT_FALSE(trees.Window(
      3,
      "scores 0 50 "
      "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s"));

  // A chosen row must be one the list holds.
  auto chosen = trees.Input(3, "scores", "row:cm93MQ");
  ASSERT_TRUE(chosen) << chosen.error();
  EXPECT_EQ(chosen->row(), "row1");
  EXPECT_FALSE(trees.Input(3, "scores", "row:cm93OQ"));
  EXPECT_FALSE(trees.Input(3, "scores", "1"));

  // A focused row the list holds outside its window may be chosen too, and
  // a focus the list lost may not.
  auto held = ShowList();
  AddRows(held, 10, 2, 20);
  held.mutable_set(0)->mutable_list()->set_focus("row3");
  held.mutable_set(0)->mutable_list()->set_focus_at(3);
  ASSERT_TRUE(trees.Apply(3, held));
  EXPECT_TRUE(trees.Input(3, "scores", "row:cm93Mw"));
  EXPECT_TRUE(trees.Input(3, "scores", "row:cm93MTA"));
  EXPECT_FALSE(trees.Input(3, "scores", "row:cm93MQ"));
  held.mutable_set(0)->mutable_list()->clear_focus_at();
  ASSERT_TRUE(trees.Apply(3, held));
  EXPECT_FALSE(trees.Input(3, "scores", "row:cm93Mw"));

  // A selected key is bounded as a row's is.
  auto selected = ShowList();
  selected.mutable_set(0)->mutable_list()->set_selected("row1");
  EXPECT_TRUE(trees.Apply(3, selected));
  selected.mutable_set(0)->mutable_list()->set_selected(std::string(65, 'k'));
  EXPECT_FALSE(trees.Apply(3, selected));
}

}  // namespace

}  // namespace ui_test
