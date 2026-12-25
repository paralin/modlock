#pragma once

#include <chrono>
#include <cstddef>
#include <cstdint>
#include <functional>
#include <map>
#include <string>
#include <vector>

#include "google/protobuf/repeated_ptr_field.h"
#include "src/wasm/controllers/controllers.pb.h"

namespace modlock::wasm {

// ControllerTable holds the controllers that players' own clients stream to
// the host, for the mods that watch them, as Controllers.tla checks. Each
// player's slot has the watchers that want it and a want epoch that grows
// each time a first watcher appears. A frame applies only while some watcher
// wants the slot and only for the current epoch, and a change frame only once
// a full frame synced the copy, so a frame from a closed watch cannot
// resurrect it. Until the client's reader reads, its frames carry the
// reader's state, which the slot shows as opening or unavailable. Each watcher keeps the presses
// and releases since its last Read, so a tap between two of its frames reaches it. Everything runs
// on the engine thread, and a Read costs one copy per watched player whatever rate the client sends
// at.
class ControllerTable {
 public:
  // kDeadline is how long a stream stays live without a frame. A client sends
  // a heartbeat at least every 50 milliseconds over an ordered QUIC stream,
  // so one lost packet holds back every later frame until QUIC resends it:
  // the next heartbeat's acknowledgement reveals the loss after about 9/8 of
  // a round trip, and the resend takes half a round trip more, a gap of
  // 150 to 250 milliseconds at round trips of 50 to 100 milliseconds. The
  // deadline covers that gap at round trips up to about 150 milliseconds, so
  // stale means the link stopped, not that QUIC is recovering a packet.
  static constexpr std::chrono::milliseconds kDeadline{500};

  // kMaxDevices is the most devices a stream holds. A client that names more
  // keeps the first ones until it removes some.
  static constexpr size_t kMaxDevices = 64;

  using Clock = std::chrono::steady_clock;

  // Wanted is called with every wanted slot, its epoch and its command
  // binding each time one of them changes.
  using Wanted = std::function<void(const controllers::ControllerWants&)>;

  // Listen sends each later change of the wanted slots to wanted, and the
  // current set at once; an empty wanted stops.
  void Listen(Wanted wanted);

  // Watch starts or stops watcher's watch of slot. The first watcher starts a
  // new epoch and the last one drops the slot's copy. A watch sets the
  // watcher's command binding to binding, or clears it when binding is null;
  // the slot's want carries the binding set most recently by a watcher that
  // still holds one, and a change of it keeps the epoch.
  void Watch(const void* watcher, int32_t slot, bool watch,
             const controllers::CommandBinding* binding = nullptr);

  // Release stops every watch watcher holds, as when its mod stops.
  void Release(const void* watcher);

  // Apply takes the frames slot's client sent, oldest first, received at now.
  // ended drops the copy after them: the client's stream ended.
  void Apply(int32_t slot,
             const google::protobuf::RepeatedPtrField<controllers::ControllerFrame>& frames,
             bool ended, Clock::time_point now);

  // Read appends each slot watcher watches to out, with the presses and
  // releases since watcher's last Read, which it then forgets.
  void Read(const void* watcher,
            google::protobuf::RepeatedPtrField<controllers::PlayerControllers>* out,
            Clock::time_point now);

 private:
  // Edges are one device's presses and releases a watcher has not read.
  struct Edges {
    std::vector<uint32_t> pressed;
    std::vector<uint32_t> released;
    std::vector<controllers::GamepadButton> pad_pressed;
    std::vector<controllers::GamepadButton> pad_released;
  };

  // Watcher is one watcher of a slot: its unread edges by device, and the
  // command binding it set with the order of setting it, zero for none.
  struct Watcher {
    std::map<uint32_t, Edges> edges;
    controllers::CommandBinding binding;
    uint64_t bound = 0;
  };

  // Stream is one watched slot: its watchers, and the copy of the client's
  // devices by id once a full frame of the current epoch synced it. Before
  // that, answer is the state the client's reader last reported, with its
  // reason.
  struct Stream {
    std::map<const void*, Watcher> watchers;
    uint32_t epoch = 0;
    bool synced = false;
    controllers::ControllerStream answer = controllers::CONTROLLER_STREAM_NONE;
    std::string reason;
    bool focused = false;
    Clock::time_point last;
    std::map<uint32_t, controllers::Controller> devices;
  };

  // ApplyFrame applies one frame of stream's epoch.
  static void ApplyFrame(Stream& stream, const controllers::ControllerFrame& frame);

  // KeepListed detaches every device frame does not list, or lists as removed.
  static void KeepListed(Stream& stream, const controllers::ControllerFrame& frame);

  // Keep replaces the kept state of state's device, and hands its presses and
  // releases to every watcher.
  static void Keep(Stream& stream, const controllers::ControllerState& state);

  // Drop forgets stream's copy and every unread edge.
  static void Drop(Stream& stream);

  // Publish sends the wanted slots to the listener.
  void Publish() const;

  // Binding returns the binding stream's want carries, or null.
  static const controllers::CommandBinding* Binding(const Stream& stream);

  // streams_ holds each watched slot, and epochs_ each slot's last epoch,
  // which outlives its watches so an epoch never repeats.
  std::map<int32_t, Stream> streams_;
  std::map<int32_t, uint32_t> epochs_;
  // binds_ counts the bindings set, ordering them.
  uint64_t binds_ = 0;
  Wanted wanted_;
};

}  // namespace modlock::wasm
