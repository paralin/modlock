#include "modlock/gameinterop/native_user_messages.h"

#include <gtest/gtest.h>

#include <array>
#include <string>
#include <utility>
#include <vector>

namespace modlock::gameinterop {
namespace {

using SoundField = NativeUserMessages::SoundField;

// Hex writes bytes as lowercase digits, to compare with recorded messages.
std::string Hex(const std::string& bytes) {
  constexpr char kDigits[] = "0123456789abcdef";
  std::string text;
  for (const unsigned char byte : bytes) {
    text += kDigits[byte >> 4];
    text += kDigits[byte & 15];
  }
  return text;
}

TEST(SoundFields, PackAsTheGameSendsThem) {
  // Each expected field was recorded in a match from CMsgSosStartSoundEvent.
  const std::vector<std::pair<SoundField, std::string>> recorded = {
      {{"position", std::array{1278.7900390625f, 10239.7666015625f, 1624.837890625f}},
       "4dce7c5a0a0c0048d99f4411ff1f46d01acb44"},
      {{"volume_atten", 1.0f}, "af64842d0804000000803f"},
      {{"position_force_from_input", true}, "5617eb750104000000803f"},
      {{"is_crouched", false}, "197506de01040000000000"},
      {{"attachment", std::string("muzzle_fx")}, "997fe0e6060400a9b353ea"},
  };
  std::vector<SoundField> all;
  std::string together;
  for (const auto& [field, bytes] : recorded) {
    EXPECT_EQ(Hex(NativeUserMessages::PackSoundFields(std::array{field})), bytes) << field.name;
    all.push_back(field);
    together += bytes;
  }

  // Several fields follow one another in order; none pack to nothing.
  EXPECT_EQ(Hex(NativeUserMessages::PackSoundFields(all)), together);
  EXPECT_TRUE(NativeUserMessages::PackSoundFields({}).empty());
}

TEST(SoundFields, NamesIgnoreCase) {
  // The game hashes a field's name in lowercase.
  EXPECT_EQ(NativeUserMessages::PackSoundFields(std::array{SoundField{"Volume_Atten", 1.0f}}),
            NativeUserMessages::PackSoundFields(std::array{SoundField{"volume_atten", 1.0f}}));
}

}  // namespace
}  // namespace modlock::gameinterop
