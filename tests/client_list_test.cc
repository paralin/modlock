#include "gameinterop/client_list.h"

#include <gtest/gtest.h>

#include <array>
#include <cstddef>
#include <cstdint>

namespace {

using modlock::gameinterop::ClientsOf;
using modlock::gameinterop::kClientCountOffset;
using modlock::gameinterop::kClientsOffset;
using modlock::gameinterop::WriteAt;

// FakeServer lays out the client list of a game server.
struct FakeServer {
  std::array<std::byte, kClientsOffset + sizeof(void*)> bytes{};

  FakeServer(std::byte* const* clients, int32_t count) {
    WriteAt(bytes.data(), kClientCountOffset, count);
    WriteAt(bytes.data(), kClientsOffset, clients);
  }
};

TEST(ClientList, ListsEachSlotIncludingEmptyOnes) {
  std::byte first{};
  std::byte third{};
  std::byte* const rows[] = {&first, nullptr, &third};
  const FakeServer server(rows, 3);
  const auto clients = ClientsOf(server.bytes.data());
  ASSERT_EQ(clients.size(), 3U);
  EXPECT_EQ(clients[0], &first);
  EXPECT_EQ(clients[1], nullptr);
  EXPECT_EQ(clients[2], &third);
}

TEST(ClientList, IsEmptyWithoutAServerElementsOrAUsableCount) {
  std::byte* const rows[] = {nullptr};
  EXPECT_TRUE(ClientsOf(nullptr).empty());
  EXPECT_TRUE(ClientsOf(FakeServer(nullptr, 3).bytes.data()).empty());
  EXPECT_TRUE(ClientsOf(FakeServer(rows, 0).bytes.data()).empty());
  EXPECT_TRUE(ClientsOf(FakeServer(rows, -1).bytes.data()).empty());
}

}  // namespace
