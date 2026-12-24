#pragma once

#include <cstdint>
#include <expected>
#include <functional>
#include <memory>
#include <string>
#include <string_view>

#include "modlock/export.h"
#include "modlock/gameinterop/native_memory.h"

namespace modlock::gameinterop {

// ClientCommandHook forwards authenticated client commands on the engine thread.
// Returning true consumes a command; all other commands retain the engine
// handler. A changeteam for a playing side that the handler leaves to the game
// first asks the route, which may send it to the other side: the game's own
// changeteam then runs for that side, so the stock hero picker opens there.
// Destruction restores the handler once the engine thread has quiesced.
class MODLOCK_API ClientCommandHook {
 public:
  using Handler = std::function<bool(int32_t, std::string_view)>;
  // TeamRoute gets the slot and the side, 2 or 3, its player chose, and
  // returns true after setting team to the side, 2 or 3, the choice goes to.
  using TeamRoute = std::function<bool(int32_t, int32_t&)>;
  static std::expected<ClientCommandHook, std::string> Install(Handler handler, TeamRoute route);
  ClientCommandHook(ClientCommandHook&&) noexcept;
  ClientCommandHook& operator=(ClientCommandHook&&) noexcept;
  ~ClientCommandHook();

 private:
  struct Impl;
  explicit ClientCommandHook(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

// RouteTeamArgument rewrites a changeteam CCommand for side 2 or 3 to team, 2
// or 3, in place: the digit in its argument vector and in its argument text.
// It reads the SDK's CCommand layout through read and write, and changes
// nothing unless the command is exactly changeteam with one one-digit
// playing side, so an unexpected layout leaves the command as it was.
MODLOCK_API bool RouteTeamArgument(void* args, int32_t team, const BoundedReader& read,
                                   const BoundedWriter& write);

}  // namespace modlock::gameinterop
