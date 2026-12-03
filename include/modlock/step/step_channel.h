#pragma once

#include <cstdint>
#include <cstring>
#include <optional>
#include <span>
#include <string>
#include <string_view>

#include "modlock/step/step_module.h"

namespace modlock::step {

// The step channel lets a player's game predict its own hero with the step
// module the server moves it with. Two messages cross it:
//
//   report  the player's game names the module it holds by sending the
//           console command "<kReportCommand> <digest in hex>"; an empty
//           argument withdraws it. The server sends blocks only to a player
//           whose report matches its own module's digest.
//
//   block   after each command the server steps for a reporting player, it
//           sends the hero's state block as the user message
//           CUserMsg_CustomGameEvent named kBlockEvent, whose data is
//           EncodeBlock's. When the hero returns to the game's own
//           movement, it sends a released block.
//
// A running block's command is the number of the command whose step produced
// it, so the block is the state a step of the next command starts from. A
// released block's command is the first command the game's own movement
// runs. The server sends a block after every step, not only after one that
// changes it, so a player's game that holds the block for a command knows
// that the server has run that command; one that lacks it predicts from its
// own record.

// kReportCommand is the console command that reports a player's module.
inline constexpr std::string_view kReportCommand = "modlock_step_module";

// kBlockEvent names the custom game event that carries a block.
inline constexpr std::string_view kBlockEvent = "modlock_step_state";

// Block is one state block the server sends.
struct Block {
  // Kind is whether the server steps the hero with the module.
  enum class Kind : uint8_t {
    // kReleased: the game's own movement moves the hero, from command on.
    kReleased = 0,
    // kRunning: state is the block after command's step.
    kRunning = 1,
  };

  int32_t command = 0;
  Kind kind = Kind::kRunning;
  State state;
};

// EncodeBlock lays a block out as: the command (i32, little-endian), the
// kind (u8), then the state block's bytes.
inline std::string EncodeBlock(const Block& block) {
  std::string data(5 + block.state.size, '\0');
  for (size_t i = 0; i < 4; ++i) {
    data[i] = static_cast<char>(static_cast<uint32_t>(block.command) >> (8 * i));
  }
  data[4] = static_cast<char>(block.kind);
  if (block.state.size != 0) {
    std::memcpy(data.data() + 5, block.state.bytes.data(), block.state.size);
  }
  return data;
}

// DecodeBlock reads EncodeBlock's layout, or nothing when data is not one.
inline std::optional<Block> DecodeBlock(std::span<const uint8_t> data) {
  if (data.size() < 5 || data.size() - 5 > kStateLimit || data[4] > 1) {
    return std::nullopt;
  }
  Block block;
  uint32_t command = 0;
  for (size_t i = 0; i < 4; ++i) {
    command |= uint32_t{data[i]} << (8 * i);
  }
  block.command = static_cast<int32_t>(command);
  block.kind = static_cast<Block::Kind>(data[4]);
  if (block.kind == Block::Kind::kReleased && data.size() != 5) {
    return std::nullopt;
  }
  block.state.size = static_cast<uint32_t>(data.size() - 5);
  if (block.state.size != 0) {
    std::memcpy(block.state.bytes.data(), data.data() + 5, block.state.size);
  }
  return block;
}

// DigestText writes a digest as 64 lowercase hex digits.
inline std::string DigestText(const Digest& digest) {
  constexpr std::string_view kHex = "0123456789abcdef";
  std::string text;
  text.reserve(digest.size() * 2);
  for (const auto byte : digest) {
    text.push_back(kHex[byte >> 4]);
    text.push_back(kHex[byte & 0xf]);
  }
  return text;
}

// ParseDigest reads DigestText's form, in either case, or nothing.
inline std::optional<Digest> ParseDigest(std::string_view text) {
  if (text.size() != 64) {
    return std::nullopt;
  }
  const auto nibble = [](char c) -> int {
    if (c >= '0' && c <= '9') {
      return c - '0';
    }
    if (c >= 'a' && c <= 'f') {
      return c - 'a' + 10;
    }
    if (c >= 'A' && c <= 'F') {
      return c - 'A' + 10;
    }
    return -1;
  };
  Digest digest{};
  for (size_t i = 0; i < digest.size(); ++i) {
    const int high = nibble(text[2 * i]);
    const int low = nibble(text[2 * i + 1]);
    if (high < 0 || low < 0) {
      return std::nullopt;
    }
    digest[i] = static_cast<uint8_t>(high << 4 | low);
  }
  return digest;
}

}  // namespace modlock::step
