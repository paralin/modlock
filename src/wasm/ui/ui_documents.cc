//go:build deps_only

#include "wasm/ui/ui_documents.h"

#include <algorithm>
#include <utility>

#include "wasm/rules.gen.h"
#include "wasm/ui/ui_text.h"

namespace modlock::wasm {
namespace {

// TakeField reads one colon-delimited field and advances past its separator.
std::string_view TakeField(std::string_view& line) {
  const auto [field, rest] = Cut(line, ':');
  line = rest.value_or(std::string_view());
  return field;
}

}  // namespace

DocumentResult UiDocuments::Take(int32_t slot, uint64_t control, uint64_t& last,
                                 std::string_view frame, Clock::time_point now) {
  // Match the control and submission before changing any pending transfer.
  if (frame.size() > 320 || Number<uint64_t>(TakeField(frame)) != control) {
    return std::nullopt;
  }
  const auto serial = Number<uint64_t>(TakeField(frame));
  if (!serial || *serial == 0) {
    return std::nullopt;
  }
  auto found = transfers_.find(slot);

  // A submission starts only while the player has none in flight. One past
  // the limit fails at once, before any of its bytes arrive.
  if (frame.starts_with("b:")) {
    const auto total = Number<uint64_t>(frame.substr(2));
    if (!total || *serial <= last || found != transfers_.end()) {
      return std::nullopt;
    }
    last = *serial;
    if (*total > rules::kDocumentDeliveredTextMax) {
      return std::unexpected(ui::DOCUMENT_FAILURE_TOO_LARGE);
    }
    const auto until = now + kDeadline + std::chrono::milliseconds(*total * 1000 / kBytesPerSecond);
    auto [started, inserted] = transfers_.try_emplace(
        slot, Transfer{control, *serial, static_cast<size_t>(*total), until, {}});
    static_cast<void>(inserted);
    started->second.bytes.reserve(static_cast<size_t>(*total));
    return std::nullopt;
  }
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
  if (frame.starts_with("p:")) {
    // Read the chunk from a copy, so a malformed chunk never leaves frame
    // looking like an end or a cancel below.
    auto chunk = frame.substr(2);
    const auto offset = Number<uint64_t>(TakeField(chunk));
    constexpr size_t kChunk = 180;
    const auto count = std::min(kChunk, transfer.total - transfer.bytes.size());
    if (offset == transfer.bytes.size() && count != 0 && chunk.size() == (count * 4 + 2) / 3) {
      if (auto decoded = DecodeBase64Url(chunk); decoded && decoded->size() == count) {
        transfer.bytes.append(*decoded);
        return std::nullopt;
      }
    }
  }

  // Any other frame ends this transfer. Remove it before calling the mod so
  // replayed completion or changes made inside its callback cannot deliver twice.
  auto bytes = std::move(transfer.bytes);
  const auto complete = bytes.size() == transfer.total;
  transfers_.erase(found);
  if (frame == "x") {
    return std::unexpected(ui::DOCUMENT_FAILURE_CANCELLED);
  }
  if (frame == "e" && complete && !bytes.contains('\0') && IsUtf8(bytes)) {
    return bytes;
  }
  return std::unexpected(ui::DOCUMENT_FAILURE_MALFORMED);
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
