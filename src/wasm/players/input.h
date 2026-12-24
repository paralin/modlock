#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "src/wasm/controllers/controllers.pb.h"
#include "src/wasm/input.pb.h"
#include "src/wasm/players/players.pb.h"
#include "try.h"
#include "wasm/core/module.h"
#include "wasm/core/services.h"
#include "wasm/core/sources.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/controller_table.h"
#include "wasm/players/input_changes.h"
#include "wasm/players/input_hooks.h"

namespace modlock::wasm {

// Input answers a mod's calls on its players' buttons and controllers:
// blocking, pressing, remapping and watching buttons, reading a player's held
// buttons, and watching their controllers. Its changes reach the shared input
// hook as an input source while it lives, and Clear releases them all.
class Input final : public Module, public InputCalls {
 public:
  using ButtonChange = InputChanges::ButtonChange;

  // services, hooks and controllers outlive the input.
  Input(GameServices& services, InputHooks& hooks, ControllerTable& controllers)
      : services_(services),
        hooks_(hooks),
        controllers_(controllers),
        registered_(hooks, &changes_) {}

  ~Input() override { controllers_.Release(this); }

  Result<> BlockInput(const wasm::InputRequest& request) override;
  Result<> BlockPlayerInput(const wasm::PlayerInputRequest& request) override;
  Result<> Press(const wasm::PlayerInputRequest& request) override;
  Result<> WatchInput(const wasm::InputRequest& request) override;
  Result<> RemapInput(const wasm::RemapInputRequest& request) override;
  Result<wasm::ButtonsResponse> Buttons(const players::PlayerRequest& request) override;
  Result<> WatchControllers(const controllers::WatchControllersRequest& request) override;

  // TakeButtonChanges returns the watched button changes since the last call,
  // in the order players made them.
  std::vector<ButtonChange> TakeButtonChanges() { return changes_.TakeChanges(); }

  // Controllers appends each player whose controllers the mod watches, with
  // the presses and releases since its last call.
  void Controllers(google::protobuf::RepeatedPtrField<controllers::PlayerControllers>* out);

  // AfterWorldEnding drops the pending presses; the blocks stay for the next
  // world.
  void AfterWorldEnding() override;

  // AfterLeave forgets the slot's blocks, presses and controller watch.
  void AfterLeave(int32_t slot) override;

  // AfterClear releases every block, press, remap and watch.
  void AfterClear() override;

 private:
  GameServices& services_;
  InputHooks& hooks_;
  ControllerTable& controllers_;
  // changes_ is the mod's blocks, presses, remap and watched buttons.
  InputChanges changes_;
  Registration<InputChanges> registered_;
};

}  // namespace modlock::wasm
