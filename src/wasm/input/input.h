#pragma once

#include <cstdint>
#include <expected>
#include <string>
#include <vector>

#include "src/wasm/controllers/controllers.pb.h"
#include "src/wasm/input.pb.h"
#include "src/wasm/players/players.pb.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"
#include "wasm/input/input_changes.h"

namespace modlock::wasm {

class GameServices;

// Input answers a mod's calls on its players' buttons and controllers:
// blocking, pressing, remapping and watching buttons, reading a player's held
// buttons, and watching their controllers. Its changes reach the shared input
// hook as an input source while it lives, and Clear releases them all.
class Input final : public Module, public InputCalls {
 public:
  using ButtonChange = InputChanges::ButtonChange;

  // services outlives the input.
  explicit Input(GameServices& services);
  ~Input() override;

  Input(const Input&) = delete;
  Input& operator=(const Input&) = delete;

  std::expected<void, std::string> BlockInput(const wasm::InputRequest& request) override;
  std::expected<void, std::string> BlockPlayerInput(
      const wasm::PlayerInputRequest& request) override;
  std::expected<void, std::string> Press(const wasm::PlayerInputRequest& request) override;
  std::expected<void, std::string> WatchInput(const wasm::InputRequest& request) override;
  std::expected<void, std::string> RemapInput(const wasm::RemapInputRequest& request) override;
  std::expected<wasm::ButtonsResponse, std::string> Buttons(
      const players::PlayerRequest& request) override;
  std::expected<void, std::string> WatchControllers(
      const controllers::WatchControllersRequest& request) override;

  // TakeButtonChanges returns the watched button changes since the last call,
  // in the order players made them.
  std::vector<ButtonChange> TakeButtonChanges();

  // Controllers appends each player whose controllers the mod watches, with
  // the presses and releases since its last call.
  void Controllers(google::protobuf::RepeatedPtrField<controllers::PlayerControllers>* out);

  // WorldEnding drops the pending presses; the blocks stay for the next world.
  void AfterWorldEnding() override;

  // Leave forgets the slot's blocks, presses and controller watch.
  void AfterLeave(int32_t slot) override;

  // Clear releases every block, press, remap and watch.
  void AfterClear() override;

 private:
  GameServices& services_;
  // changes_ is the mod's blocks, presses, remap and watched buttons.
  InputChanges changes_;
};

}  // namespace modlock::wasm
