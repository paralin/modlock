#pragma once

#include <chrono>
#include <cstddef>
#include <cstdint>
#include <expected>
#include <functional>
#include <map>
#include <memory>
#include <mutex>
#include <optional>
#include <span>
#include <string>
#include <string_view>

#include "modlock/export.h"

namespace modlock::gameinterop {

// ConvarStatus is the client's native EQueryCvarValueStatus: whether a reply
// carries the variable's value, and why not.
enum class ConvarStatus : int32_t {
  kValue = 0,
  kNotFound = 1,
  kNotAConvar = 2,
  kProtected = 3,
};

// ConvarReply is one client's answer to a console variable query.
struct ConvarReply {
  int32_t cookie = 0;
  ConvarStatus status = ConvarStatus::kValue;
  std::string name;
  // value is the variable's value as text, when status is kValue.
  std::string value;
};

// ConvarFailure says why a query ended without a reply: its deadline passed,
// or the player it asked left, so the slot now holds another connection or
// none.
enum class ConvarFailure {
  kTimeout,
  kLeft,
};

// ConvarOutcome ends one query.
using ConvarOutcome = std::expected<ConvarReply, ConvarFailure>;

// ConvarClient is what a slot holds when a query is taken: the generation of
// its connected human, and whether that client is silent, having sent the
// server nothing for longer than a client streaming commands ever pauses.
struct ConvarClient {
  uint32_t generation = 0;
  bool silent = false;
};

// ConvarMailbox holds each query's reply from the moment it is asked until
// its owner takes the outcome. Each query belongs to the slot and connection
// generation it asked and has its own deadline, so a reply that never comes
// ends the query as a timeout and holds up nothing else.
//
// A query's deadline measures the time its client spends talking, not the
// time it spends stalled: a client still loading its first map, or frozen by
// its machine, sends nothing and cannot answer, so the time between two takes
// that find the client silent moves the deadline later by as much. A client
// that stays silent is dropped by its net channel's own timeout, which ends
// the query as kLeft. Asking and taking happen on the frame thread; replies
// may arrive on any thread, so every method locks.
class MODLOCK_API ConvarMailbox {
 public:
  // kMaxQueries bounds the queries waiting at once.
  static constexpr size_t kMaxQueries = 256;

  // Ask opens a query for cookie, asked of slot on generation, which waits
  // until deadline. It refuses past kMaxQueries after dropping the expired
  // queries nobody took, and refuses a cookie already open.
  [[nodiscard]] std::expected<void, std::string> Ask(
      int32_t cookie, int32_t slot, uint32_t generation,
      std::chrono::steady_clock::time_point deadline);

  // Deliver records reply from the client in slot. A reply whose cookie no
  // query waits for, that a different slot sent, or that comes after its
  // query already has one is dropped, and Deliver returns false.
  bool Deliver(int32_t slot, ConvarReply reply);

  // ClientOf returns the client a slot holds now, or nothing when no human
  // is connected there.
  using ClientOf = std::function<std::optional<ConvarClient>(int32_t slot)>;

  // Take returns how cookie's query ended by now and forgets it, or nothing
  // while it still waits. A query whose slot no longer holds the connection
  // it asked, by client_of, ends as kLeft even with a reply in hand. When
  // client_of finds the client silent, the time since the query's previous
  // take moves its deadline later. A cookie the mailbox does not hold, such
  // as one dropped as expired, reads as kTimeout.
  [[nodiscard]] std::optional<ConvarOutcome> Take(int32_t cookie,
                                                  std::chrono::steady_clock::time_point now,
                                                  const ClientOf& client_of);

  // Forget drops cookie's query, so its reply is dropped when it arrives.
  void Forget(int32_t cookie);

  // Size counts the queries the mailbox holds.
  [[nodiscard]] size_t Size() const;

 private:
  struct Query {
    int32_t slot = 0;
    uint32_t generation = 0;
    std::chrono::steady_clock::time_point deadline;
    // taken is the time of the query's previous take, from which a silent
    // client's stall is measured.
    std::optional<std::chrono::steady_clock::time_point> taken;
    std::optional<ConvarReply> reply;
  };

  mutable std::mutex lock_;
  std::map<int32_t, Query> queries_;
};

// ClientConvarQueries asks a player's client for the value of one of its
// console variables, as the engine's svc_GetCvarValue does, and holds the
// answer for the query that asked.
//
// Every client answers a query with clc_RespondCvarValue. The engine hands the
// answer to CServerSideClient's respond-cvar-value method, which in Deadlock
// is a stub that returns true. Install replaces that one dispatch entry with a
// reader that copies the answer into the mailbox and returns true, as the stub
// does. It installs nothing unless the entry is that stub, so the engine's own
// handling is never displaced. The reader parses the reply through the
// engine's own serializer into Modlock's copy of the message, so a layout
// change in the engine drops replies rather than misreading them.
//
// Install, Query, Take and Forget run on the engine's frame thread. The hook
// stays until the object is destroyed, which restores the stub.
class MODLOCK_API ClientConvarQueries {
 public:
  // kMaxTimeout bounds how long a query waits while its client talks.
  static constexpr std::chrono::milliseconds kMaxTimeout{30'000};

  // kSilence is how long a client sends nothing before its queries stop
  // counting down. A connected client sends commands every tick, so a gap
  // this long is a stall.
  static constexpr std::chrono::milliseconds kSilence{1'000};

  // Decode reads one serialized clc_RespondCvarValue, a varint byte count and
  // then the protobuf, and refuses anything else, including a reply without a
  // cookie, with an unknown status or with text that is not UTF-8. A refused
  // reply is dropped, so its query ends as a timeout.
  static std::optional<ConvarReply> Decode(std::span<const uint8_t> serialized);

  // Install hooks the reply handler and resolves the query sender. Only one
  // may be installed in the process.
  static std::expected<ClientConvarQueries, std::string> Install();

  ClientConvarQueries(ClientConvarQueries&&) noexcept;
  ClientConvarQueries& operator=(ClientConvarQueries&&) noexcept;
  ~ClientConvarQueries();

  // Query asks the fully connected human in slot for the console variable
  // name and returns the query's cookie, unique in the process. The query
  // waits timeout, at most kMaxTimeout, or kMaxTimeout for zero.
  [[nodiscard]] std::expected<int32_t, std::string> Query(int32_t slot, std::string_view name,
                                                          std::chrono::milliseconds timeout);

  // Take returns how cookie's query ended and forgets it, or nothing while it
  // waits, as ConvarMailbox::Take describes, against the slot's connection
  // now. The client counts as silent once its net channel has received
  // nothing for kSilence.
  [[nodiscard]] std::optional<ConvarOutcome> Take(int32_t cookie);

  // Forget drops cookie's query.
  void Forget(int32_t cookie);

 private:
  struct Impl;
  explicit ClientConvarQueries(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock::gameinterop
