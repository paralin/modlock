//go:build deps_only

#include "wasm/ui/ui_documents.h"

#include <algorithm>
#include <utility>

#include "wasm/ui/client_text.h"

namespace modlock::wasm {
namespace {

// A frame is "<control>:<submission>:" and then "b:<bytes>" to begin a document
// of that size, "p:<offset>:<base64url>" for its next part, "e" to end it or
// "x" to cancel it.
constexpr std::string_view kBegin = "b:";
constexpr std::string_view kPart = "p:";
constexpr std::string_view kEnd = "e";
constexpr std::string_view kCancel = "x";

// kMaxFrame bounds a frame's characters, and kChunk is the bytes of the
// document every part but the last carries.
constexpr size_t kMaxFrame = 320;
constexpr size_t kChunk = 180;

}  // namespace

DocumentResult UiDocuments::Take(int32_t slot, uint64_t control, uint64_t& last,
                                 std::string_view frame, Clock::time_point now) {
  // Match the control and submission before changing any pending transfer.
  if (frame.size() > kMaxFrame) {
    return std::nullopt;
  }
  const auto controlled = Cut(frame, ':');
  if (ReadNumber<uint64_t>(controlled.before) != control) {
    return std::nullopt;
  }
  const auto numbered = Cut(controlled.after, ':');
  const auto serial = ReadNumber<uint64_t>(numbered.before);
  if (!serial || *serial == 0) {
    return std::nullopt;
  }

  // A frame is a begin, or belongs to the submission in flight.
  const auto body = numbered.after;
  if (body.starts_with(kBegin)) {
    return Begin(slot, control, *serial, last, body.substr(kBegin.size()), now);
  }
  const auto found = transfers_.find(slot);
  if (found == transfers_.end() || found->second.control != control ||
      found->second.serial != *serial) {
    return std::nullopt;
  }

  // A frame after the deadline ends the transfer as expired, even before the
  // tick's expiry reaches it.
  auto& transfer = found->second;
  if (now >= transfer.until) {
    transfers_.erase(found);
    return std::unexpected(ui::DOCUMENT_FAILURE_EXPIRED);
  }
  if (body.starts_with(kPart) && Append(transfer, body.substr(kPart.size()))) {
    return std::nullopt;
  }

  // Any other frame ends this transfer. Remove it before calling the mod so
  // replayed completion or changes made inside its callback cannot deliver twice.
  auto bytes = std::move(transfer.bytes);
  const auto complete = bytes.size() == transfer.total;
  transfers_.erase(found);
  if (body == kCancel) {
    return std::unexpected(ui::DOCUMENT_FAILURE_CANCELLED);
  }
  if (body == kEnd && complete && !bytes.contains('\0') && IsUtf8(bytes)) {
    return bytes;
  }
  return std::unexpected(ui::DOCUMENT_FAILURE_MALFORMED);
}

DocumentResult UiDocuments::Begin(int32_t slot, uint64_t control, uint64_t serial, uint64_t& last,
                                  std::string_view size, Clock::time_point now) {
  // A submission starts only while the player has none in flight.
  const auto total = ReadNumber<uint64_t>(size);
  if (!total || serial <= last || transfers_.contains(slot)) {
    return std::nullopt;
  }

  // One past the limit fails at once, before any of its bytes arrive.
  last = serial;
  if (*total > kLimit) {
    return std::unexpected(ui::DOCUMENT_FAILURE_TOO_LARGE);
  }
  const auto sending = std::chrono::milliseconds(*total * 1000 / kBytesPerSecond);
  auto& started = transfers_[slot];
  started = {.control = control,
             .serial = serial,
             .total = static_cast<size_t>(*total),
             .until = now + kDeadline + sending,
             .bytes = {}};
  started.bytes.reserve(started.total);
  return std::nullopt;
}

bool UiDocuments::Append(Transfer& transfer, std::string_view part) {
  // A part names where it goes, and fills a frame unless it is the last.
  const auto placed = Cut(part, ':');
  const auto offset = ReadNumber<uint64_t>(placed.before);
  const auto count = std::min(kChunk, transfer.total - transfer.bytes.size());
  if (offset != transfer.bytes.size() || count == 0 ||
      placed.after.size() != Base64UrlSize(count)) {
    return false;
  }
  const auto decoded = DecodeBase64Url(placed.after);
  if (!decoded || decoded->size() != count) {
    return false;
  }
  transfer.bytes.append(*decoded);
  return true;
}

void UiDocuments::Cancel(int32_t slot, uint64_t control) {
  const auto found = transfers_.find(slot);
  if (found != transfers_.end() && found->second.control == control) {
    transfers_.erase(found);
  }
}

std::vector<int32_t> UiDocuments::Expire(Clock::time_point now,
                                         const std::map<int32_t, uint64_t>& controls) {
  // A player has at most one transfer, so the walk is short.
  std::vector<int32_t> expired;
  for (auto each = transfers_.begin(); each != transfers_.end();) {
    const auto owner = controls.find(each->first);
    if (now >= each->second.until && owner != controls.end() &&
        owner->second == each->second.control) {
      expired.push_back(each->first);
      each = transfers_.erase(each);
    } else {
      ++each;
    }
  }
  return expired;
}

}  // namespace modlock::wasm
