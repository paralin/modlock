//go:build deps_only

#include "wasm/controllers/controller_table.h"

#include <set>
#include <utility>

namespace modlock::wasm {

namespace {

// Append adds the values of from to the end of to.
template <typename To, typename From>
void Append(To& to, const From& from) {
  to.insert(to.end(), from.begin(), from.end());
}

}  // namespace

void ControllerTable::Listen(Wanted wanted) {
  wanted_ = std::move(wanted);
  Publish();
}

void ControllerTable::Watch(const void* watcher, int32_t slot, bool watch,
                            const controllers::CommandBinding* binding) {
  // A stop forgets the watcher, and the last one the slot's copy.
  if (!watch) {
    const auto found = streams_.find(slot);
    if (found == streams_.end()) {
      return;
    }
    const auto mine = found->second.watchers.find(watcher);
    if (mine == found->second.watchers.end()) {
      return;
    }
    const bool bound = mine->second.bound != 0;
    found->second.watchers.erase(mine);
    if (found->second.watchers.empty()) {
      streams_.erase(found);
      Publish();
    } else if (bound) {
      Publish();
    }
    return;
  }

  // The first watcher of a slot starts its next epoch.
  auto& stream = streams_[slot];
  const bool first = stream.watchers.empty();
  const auto [mine, added] = stream.watchers.try_emplace(watcher);
  if (first) {
    stream.epoch = ++epochs_[slot];
  }

  // Keep the watcher's binding; a new one, or a cleared one, may change the
  // slot's want.
  auto& entry = mine->second;
  const bool had = entry.bound != 0;
  if (binding != nullptr && had &&
      entry.binding.SerializeAsString() == binding->SerializeAsString()) {
    return;
  }
  if (binding != nullptr) {
    entry.binding = *binding;
    entry.bound = ++binds_;
  } else {
    entry.binding.Clear();
    entry.bound = 0;
  }
  if (first || binding != nullptr || had) {
    Publish();
  }
}

void ControllerTable::Release(const void* watcher) {
  bool changed = false;
  for (auto it = streams_.begin(); it != streams_.end();) {
    // Forget the watcher, and each slot it watched alone.
    const auto mine = it->second.watchers.find(watcher);
    if (mine != it->second.watchers.end()) {
      changed = changed || mine->second.bound != 0;
      it->second.watchers.erase(mine);
    }
    if (it->second.watchers.empty()) {
      it = streams_.erase(it);
      changed = true;
    } else {
      ++it;
    }
  }
  if (changed) {
    Publish();
  }
}

void ControllerTable::Apply(
    int32_t slot, const google::protobuf::RepeatedPtrField<controllers::ControllerFrame>& frames,
    bool ended, Clock::time_point now) {
  // A slot nobody watches takes nothing.
  const auto found = streams_.find(slot);
  if (found == streams_.end()) {
    return;
  }
  auto& stream = found->second;

  // Apply the current epoch's frames, changes only once a full frame synced.
  for (const auto& frame : frames) {
    if (frame.epoch() != stream.epoch || (!frame.full() && !stream.synced)) {
      continue;
    }
    ApplyFrame(stream, frame);
    stream.last = now;
  }
  if (ended) {
    Drop(stream);
  }
}

void ControllerTable::Read(const void* watcher,
                           google::protobuf::RepeatedPtrField<controllers::PlayerControllers>* out,
                           Clock::time_point now) {
  for (auto& [slot, stream] : streams_) {
    const auto mine = stream.watchers.find(watcher);
    if (mine == stream.watchers.end()) {
      continue;
    }

    // Name the stream's state, as Controllers.tla's State does.
    auto* player = out->Add();
    player->set_player(slot);
    if (!stream.synced) {
      player->set_stream(stream.answer);
      player->set_reason(stream.reason);
      continue;
    }
    if (now - stream.last > kDeadline) {
      player->set_stream(controllers::CONTROLLER_STREAM_STALE);
    } else if (!stream.focused) {
      player->set_stream(controllers::CONTROLLER_STREAM_UNFOCUSED);
    } else {
      player->set_stream(controllers::CONTROLLER_STREAM_LIVE);
    }

    // List each device with the edges this watcher has not read.
    auto& edges = mine->second.edges;
    for (const auto& [id, device] : stream.devices) {
      auto* controller = player->add_controllers();
      *controller = device;
      const auto unread = edges.find(id);
      if (unread == edges.end()) {
        continue;
      }
      auto* state = controller->mutable_state();
      state->mutable_pressed()->Add(unread->second.pressed.begin(), unread->second.pressed.end());
      state->mutable_released()->Add(unread->second.released.begin(),
                                     unread->second.released.end());
      if (state->has_gamepad()) {
        auto* pad = state->mutable_gamepad();
        for (const auto button : unread->second.pad_pressed) {
          pad->add_pressed(button);
        }
        for (const auto button : unread->second.pad_released) {
          pad->add_released(button);
        }
      }
    }
    edges.clear();
  }
}

void ControllerTable::ApplyFrame(Stream& stream, const controllers::ControllerFrame& frame) {
  // A reader that is not reading replaces the copy with its state.
  if (frame.reader() != controllers::CONTROLLER_READER_READING) {
    Drop(stream);
    stream.answer = frame.reader() == controllers::CONTROLLER_READER_OPENING
                        ? controllers::CONTROLLER_STREAM_OPENING
                        : controllers::CONTROLLER_STREAM_UNAVAILABLE;
    stream.reason = frame.reason();
    return;
  }

  // Attach the new devices, detach the others, and keep each changed state.
  KeepListed(stream, frame);
  for (const auto& info : frame.added()) {
    if (stream.devices.size() == kMaxDevices && !stream.devices.contains(info.id())) {
      continue;
    }
    auto& device = stream.devices[info.id()];
    *device.mutable_info() = info;
    device.mutable_state()->set_id(info.id());
  }
  for (const auto& state : frame.changed()) {
    Keep(stream, state);
  }
  stream.focused = frame.focused();
  stream.synced = true;
  stream.answer = controllers::CONTROLLER_STREAM_NONE;
  stream.reason.clear();
}

void ControllerTable::KeepListed(Stream& stream, const controllers::ControllerFrame& frame) {
  // A full frame lists every device, and a change frame the detached ones.
  std::set<uint32_t> added;
  for (const auto& info : frame.added()) {
    added.insert(info.id());
  }
  const std::set<uint32_t> removed(frame.removed().begin(), frame.removed().end());
  const auto gone = [&](const auto& entry) {
    return (frame.full() && !added.contains(entry.first)) || removed.contains(entry.first);
  };

  // Forget their devices, and the edges nobody has read.
  std::erase_if(stream.devices, gone);
  for (auto& [watcher, entry] : stream.watchers) {
    std::erase_if(entry.edges, gone);
  }
}

void ControllerTable::Keep(Stream& stream, const controllers::ControllerState& state) {
  const auto device = stream.devices.find(state.id());
  if (device == stream.devices.end()) {
    return;
  }

  // Hand the edges to every watcher.
  for (auto& [watcher, entry] : stream.watchers) {
    auto& unread = entry.edges[state.id()];
    Append(unread.pressed, state.pressed());
    Append(unread.released, state.released());
    for (const auto button : state.gamepad().pressed()) {
      unread.pad_pressed.push_back(static_cast<controllers::GamepadButton>(button));
    }
    for (const auto button : state.gamepad().released()) {
      unread.pad_released.push_back(static_cast<controllers::GamepadButton>(button));
    }
  }

  // Keep the state without them.
  auto* kept = device->second.mutable_state();
  *kept = state;
  kept->clear_pressed();
  kept->clear_released();
  if (kept->has_gamepad()) {
    kept->mutable_gamepad()->clear_pressed();
    kept->mutable_gamepad()->clear_released();
  }
}

void ControllerTable::Drop(Stream& stream) {
  stream.synced = false;
  stream.answer = controllers::CONTROLLER_STREAM_NONE;
  stream.reason.clear();
  stream.focused = false;
  stream.devices.clear();
  for (auto& [watcher, entry] : stream.watchers) {
    entry.edges.clear();
  }
}

void ControllerTable::Publish() const {
  if (!wanted_) {
    return;
  }
  controllers::ControllerWants wants;
  for (const auto& [slot, stream] : streams_) {
    auto* want = wants.add_wants();
    want->set_player(slot);
    want->set_epoch(stream.epoch);
    if (const auto* binding = Binding(stream)) {
      *want->mutable_binding() = *binding;
    }
  }
  wanted_(wants);
}

const controllers::CommandBinding* ControllerTable::Binding(const Stream& stream) {
  const Watcher* newest = nullptr;
  for (const auto& [watcher, entry] : stream.watchers) {
    if (entry.bound != 0 && (newest == nullptr || entry.bound > newest->bound)) {
      newest = &entry;
    }
  }
  return newest == nullptr ? nullptr : &newest->binding;
}

}  // namespace modlock::wasm
