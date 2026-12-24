#pragma once

#include <cstddef>
#include <cstdint>
#include <expected>
#include <iterator>
#include <ostream>
#include <string>

#include "code_bytes.h"

namespace modlock::gameinterop {

// CodeSite is a place inside a game function: a signature, the offset from its
// first byte and the instructions there.
struct CodeSite {
  const char* id;
  size_t offset;
  CodeBytes code;
};

// SiteAddress returns where site is in the code its signature matched, or an
// error when the instructions there are not the ones a hook was written for.
inline std::expected<uint8_t*, std::string> SiteAddress(const CodeSite& site, uint8_t* match) {
  auto* address = match + site.offset;
  if (!CodeMatches(address, site.code.span())) {
    return std::unexpected(std::string(site.id) + " has other code at its hook");
  }
  return address;
}

// ReportLoss writes why a hook is missing and what play loses without it.
inline void ReportLoss(std::ostream& log, const std::expected<void, std::string>& installed,
                       const char* loss) {
  if (!installed) {
    log << "[modlock] free-for-all: " << installed.error() << "; " << loss << "\n";
  }
}

// InstallRows calls install with the index of each row. A row that fails is
// reported with its loss, and the others are installed all the same.
template <typename Rows, typename Install>
void InstallRows(const Rows& rows, std::ostream& log, Install install) {
  for (size_t row = 0; row < std::size(rows); ++row) {
    ReportLoss(log, install(row), rows[row].loss);
  }
}

}  // namespace modlock::gameinterop
