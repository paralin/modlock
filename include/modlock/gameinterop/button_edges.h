#pragma once

#include <array>
#include <cstdint>
#include <optional>

namespace modlock::gameinterop {

// ButtonEdges turns one player's stream of commands into button changes, each
// reported once. A client sends a command again when its packet may have been
// lost, so the same command can arrive twice. The number each one carries
// tells them apart. Each connection counts its commands from its own start.
class ButtonEdges {
 public:
  // Change is the buttons one command pressed and released. A button in both
  // went down and came up again within the command.
  struct Change {
    uint64_t pressed = 0;
    uint64_t released = 0;
  };

  // Fold takes the next command that arrived, with its connection, its number
  // and its button state: the held, changed and scroll masks, which spell the
  // game's EInButtonState for each button. It returns no change for a command
  // it has folded before.
  Change Fold(uint64_t connection, int32_t number, const std::array<uint64_t, 3>& state) {
    // Forget the connection before, which shares nothing with this one but the
    // slot.
    if (last_ && last_->connection != connection) {
      last_.reset();
    }

    // Skip a command that came again. A number far behind belongs to a client
    // that counts from the start again.
    const auto [held, changed, scroll] = state;
    if (last_ && number <= last_->number && last_->number - number < kRestart) {
      return {};
    }
    if (last_ && number <= last_->number) {
      last_.reset();
    }

    // Compare with the command before. Its held mask, unlike the changed one,
    // also shows a change whose own command never arrived. In the first
    // command a button that did not change was down already.
    const auto last = last_.value_or(Last{.held = held & ~changed});
    last_ = Last{.connection = connection,
                 .number = number,
                 .held = held,
                 .changed = changed,
                 .scroll = scroll};
    const uint64_t tapped = ~held & ~last.held & scroll & ~last.scroll;
    const uint64_t again = held & last.held & (changed | scroll) & ~(last.changed | last.scroll);
    return {.pressed = (held & ~last.held) | tapped | again,
            .released = (~held & last.held) | tapped};
  }

 private:
  // kRestart is how far behind the last number, in ticks, a new count begins.
  // It is two seconds, and a client sends a command again within a few ticks.
  static constexpr int32_t kRestart = 128;

  struct Last {
    uint64_t connection = 0;
    int32_t number = 0;
    uint64_t held = 0;
    uint64_t changed = 0;
    uint64_t scroll = 0;
  };

  std::optional<Last> last_;
};

}  // namespace modlock::gameinterop
