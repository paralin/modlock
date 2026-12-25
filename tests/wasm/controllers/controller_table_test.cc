// Contract tests for the controllers a mod watches: a mod reads a player's
// controllers only from the current watch's frames, with every press and
// release since its previous frame.
#include "wasm/controllers/controller_table.h"

#include <chrono>
#include <cstdint>
#include <utility>
#include <vector>

#include "gtest/gtest.h"

namespace {

TEST(ControllerTable, KeepsEachWatchersPressesAndOnlyTheCurrentEpoch) {
  namespace controllers = modlock::wasm::controllers;
  using Table = modlock::wasm::ControllerTable;
  Table table;
  std::vector<controllers::ControllerWants> wants;
  table.Listen([&](const controllers::ControllerWants& next) { wants.push_back(next); });
  const auto start = Table::Clock::now();
  int mod = 0;

  // Frame builds one frame of epoch for device 7, with button 0's edges.
  auto frame = [](uint32_t epoch, bool full, std::vector<uint32_t> pressed,
                  std::vector<uint32_t> released) {
    google::protobuf::RepeatedPtrField<controllers::ControllerFrame> frames;
    auto* f = frames.Add();
    f->set_epoch(epoch);
    f->set_full(full);
    f->set_focused(true);
    if (full) {
      f->add_added()->set_id(7);
    }
    auto* state = f->add_changed();
    state->set_id(7);
    state->add_axes(0.5F);
    state->mutable_pressed()->Add(pressed.begin(), pressed.end());
    state->mutable_released()->Add(released.begin(), released.end());
    return frames;
  };
  // Read lists what the mod reads at now.
  auto read = [&](Table::Clock::time_point now) {
    google::protobuf::RepeatedPtrField<controllers::PlayerControllers> out;
    table.Read(&mod, &out, now);
    return out;
  };

  // A watch is wanted with its epoch, and shows no stream until a full frame.
  table.Watch(&mod, 3, true);
  ASSERT_EQ(wants.size(), 2u);
  ASSERT_EQ(wants.back().wants_size(), 1);
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
  table.Apply(3, frame(1, false, {0}, {}), false, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_NONE);

  // A tap between two of the mod's frames reaches it as a press and a
  // release, once.
  table.Apply(3, frame(1, true, {0}, {}), false, start);
  table.Apply(3, frame(1, false, {}, {0}), false, start);
  auto listed = read(start);
  ASSERT_EQ(listed[0].stream(), controllers::CONTROLLER_STREAM_LIVE);
  ASSERT_EQ(listed[0].controllers_size(), 1);
  EXPECT_EQ(listed[0].controllers(0).state().axes(0), 0.5F);
  EXPECT_EQ(listed[0].controllers(0).state().pressed_size(), 1);
  EXPECT_EQ(listed[0].controllers(0).state().released_size(), 1);
  EXPECT_EQ(read(start)[0].controllers(0).state().pressed_size(), 0);

  // A gap of 250 ms, as while QUIC resends one lost packet, stays live.
  EXPECT_EQ(read(start + std::chrono::milliseconds(250))[0].stream(),
            controllers::CONTROLLER_STREAM_LIVE);

  // Past the deadline the stream is stale and keeps its last state.
  listed = read(start + Table::kDeadline + std::chrono::milliseconds(1));
  EXPECT_EQ(listed[0].stream(), controllers::CONTROLLER_STREAM_STALE);
  EXPECT_EQ(listed[0].controllers_size(), 1);

  // A watch that ends and starts again is a new epoch, which the old
  // epoch's frames do not sync.
  table.Watch(&mod, 3, false);
  table.Watch(&mod, 3, true);
  EXPECT_EQ(wants.back().wants(0).epoch(), 2u);
  table.Apply(3, frame(1, true, {}, {}), false, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_NONE);

  // A reader that is opening or unavailable shows its state and reason,
  // with no deadline, until its full set arrives.
  auto answer = [](uint32_t epoch, controllers::ControllerReader reader, const char* reason) {
    google::protobuf::RepeatedPtrField<controllers::ControllerFrame> frames;
    auto* f = frames.Add();
    f->set_epoch(epoch);
    f->set_full(true);
    f->set_reader(reader);
    f->set_reason(reason);
    return frames;
  };
  table.Apply(3, answer(2, controllers::CONTROLLER_READER_OPENING, ""), false, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_OPENING);
  table.Apply(3, answer(2, controllers::CONTROLLER_READER_UNAVAILABLE, "no SDL3"), false, start);
  listed = read(start + Table::kDeadline * 2);
  EXPECT_EQ(listed[0].stream(), controllers::CONTROLLER_STREAM_UNAVAILABLE);
  EXPECT_EQ(listed[0].reason(), "no SDL3");
  EXPECT_EQ(listed[0].controllers_size(), 0);

  // An ended stream shows none again, and the mod's stop unwants the slot.
  table.Apply(3, frame(2, true, {}, {}), false, start);
  EXPECT_EQ(read(start)[0].reason(), "");
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_LIVE);
  table.Apply(3, {}, true, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_NONE);
  table.Release(&mod);
  EXPECT_EQ(wants.back().wants_size(), 0);
  EXPECT_TRUE(read(start).empty());
}

TEST(ControllerTable, KeepsAtMostItsDeviceLimit) {
  namespace controllers = modlock::wasm::controllers;
  using Table = modlock::wasm::ControllerTable;
  Table table;
  int mod = 0;
  table.Watch(&mod, 3, true);

  // Name a new device in each frame, twice as many as the table keeps.
  const auto now = Table::Clock::now();
  google::protobuf::RepeatedPtrField<controllers::ControllerFrame> frames;
  for (uint32_t id = 0; id < 2 * Table::kMaxDevices; ++id) {
    auto* frame = frames.Add();
    frame->set_epoch(1);
    frame->set_full(id == 0);
    frame->add_added()->set_id(id);
  }
  table.Apply(3, frames, false, now);

  // Read back the first devices named.
  google::protobuf::RepeatedPtrField<controllers::PlayerControllers> out;
  table.Read(&mod, &out, now);
  ASSERT_EQ(out.size(), 1);
  EXPECT_EQ(out[0].controllers_size(), static_cast<int>(Table::kMaxDevices));
  EXPECT_EQ(out[0].controllers(0).info().id(), 0u);
}

TEST(ControllerTable, WantCarriesTheNewestHeldBinding) {
  namespace controllers = modlock::wasm::controllers;
  modlock::wasm::ControllerTable table;
  std::vector<controllers::ControllerWants> wants;
  table.Listen([&](const controllers::ControllerWants& next) { wants.push_back(next); });
  int first = 0;
  int second = 0;
  controllers::CommandBinding sticks;
  sticks.set_marker(1);
  controllers::CommandBinding other;
  other.set_marker(2);

  // A watch with a binding carries it, at the watch's epoch.
  table.Watch(&first, 3, true, &sticks);
  ASSERT_EQ(wants.back().wants_size(), 1);
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
  EXPECT_EQ(wants.back().wants(0).binding().marker(), 1u);

  // The same binding again publishes nothing; a second watcher's binding
  // replaces it and keeps the epoch.
  const auto published = wants.size();
  table.Watch(&first, 3, true, &sticks);
  EXPECT_EQ(wants.size(), published);
  table.Watch(&second, 3, true, &other);
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
  EXPECT_EQ(wants.back().wants(0).binding().marker(), 2u);

  // The newest watcher's stop restores the older binding, and the last
  // binding cleared leaves none.
  table.Watch(&second, 3, false);
  EXPECT_EQ(wants.back().wants(0).binding().marker(), 1u);
  table.Watch(&first, 3, true);
  EXPECT_FALSE(wants.back().wants(0).has_binding());
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
}

}  // namespace
