#pragma once

#include <google/protobuf/io/coded_stream.h>
#include <google/protobuf/io/zero_copy_stream_impl_lite.h>
#include <google/protobuf/message_lite.h>

#include <cstddef>
#include <cstdint>
#include <optional>
#include <span>
#include <string>

#include "native_network_messages.h"

namespace modlock::gameinterop {

// The engine frames each message it serializes as a varint byte count and then
// the protobuf.

// FramedPayload returns the protobuf bytes of one frame of at most limit
// bytes, or nothing unless its count covers exactly the rest.
inline std::optional<std::span<const uint8_t>> FramedPayload(std::span<const uint8_t> frame,
                                                             size_t limit = kMaxUserMessageSize) {
  if (frame.empty() || frame.size() > limit) {
    return std::nullopt;
  }
  google::protobuf::io::CodedInputStream input(frame.data(), static_cast<int>(frame.size()));
  uint32_t size = 0;
  if (!input.ReadVarint32(&size) || size != frame.size() - input.CurrentPosition()) {
    return std::nullopt;
  }
  return frame.last(size);
}

// ParseFramed reads the one message frame holds into message.
inline bool ParseFramed(std::span<const uint8_t> frame, google::protobuf::MessageLite& message) {
  const auto payload = FramedPayload(frame);
  return payload && message.ParseFromArray(payload->data(), static_cast<int>(payload->size()));
}

// FrameMessage serializes message into a frame, or returns nothing when the
// message cannot be serialized.
inline std::optional<std::string> FrameMessage(const google::protobuf::MessageLite& message) {
  std::string frame;
  {
    google::protobuf::io::StringOutputStream stream(&frame);
    google::protobuf::io::CodedOutputStream output(&stream);
    output.WriteVarint32(static_cast<uint32_t>(message.ByteSizeLong()));
    if (!message.SerializeToCodedStream(&output) || output.HadError()) {
      return std::nullopt;
    }
  }
  return frame;
}

}  // namespace modlock::gameinterop
