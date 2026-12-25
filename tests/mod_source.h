// Test helpers that read a mod's built module and pack its sources as modlock
// build does.
#pragma once

#include <cstdint>
#include <fstream>
#include <iterator>
#include <string>
#include <utility>
#include <vector>

// ReadFile returns the bytes of a built module or a script.
inline std::vector<uint8_t> ReadFile(const char* path) {
  std::ifstream file(path, std::ios::binary);
  return {std::istreambuf_iterator<char>(file), std::istreambuf_iterator<char>()};
}

// Zip returns an uncompressed zip of files, by path, as modlock build writes
// a Luau or Python mod's sources. It leaves the checksums zero, which the
// runtime does not read.
inline std::string Zip(const std::vector<std::pair<std::string, std::string>>& files) {
  // Little appends value as size little-endian bytes; bytes past the fourth
  // are zero.
  const auto little = [](std::string& out, uint32_t value, int size) {
    for (int i = 0; i < size; ++i) {
      out += static_cast<char>(i < 4 ? value >> (8 * i) : 0);
    }
  };

  // Write each file after its local header, and its central directory entry.
  std::string zip, directory;
  for (const auto& [name, data] : files) {
    // Write the file's local header: signature, version and flags.
    const auto offset = static_cast<uint32_t>(zip.size());
    little(zip, 0x04034b50, 4);
    little(zip, 20, 2);
    little(zip, 0, 2 + 2 + 4 + 4);

    // Then its sizes, name and data.
    little(zip, data.size(), 4);
    little(zip, data.size(), 4);
    little(zip, name.size(), 2);
    little(zip, 0, 2);
    zip += name + data;

    // Write its central directory entry: signature, versions and flags.
    little(directory, 0x02014b50, 4);
    little(directory, 20, 2);
    little(directory, 20, 2);
    little(directory, 0, 2 + 2 + 4 + 4);

    // Then its sizes, name and offset.
    little(directory, data.size(), 4);
    little(directory, data.size(), 4);
    little(directory, name.size(), 2);
    little(directory, 0, 2 + 2 + 2 + 2 + 4);
    little(directory, offset, 4);
    directory += name;
  }

  // End with the directory and the record that locates it.
  const auto start = static_cast<uint32_t>(zip.size());
  zip += directory;

  // Close with the record that locates the directory.
  little(zip, 0x06054b50, 4);
  little(zip, 0, 2 + 2);
  little(zip, files.size(), 2);
  little(zip, files.size(), 2);
  little(zip, directory.size(), 4);
  little(zip, start, 4);
  little(zip, 0, 2);
  return zip;
}

// Text returns the contents of a source file.
inline std::string Text(const std::string& path) {
  const auto bytes = ReadFile(path.c_str());
  return {bytes.begin(), bytes.end()};
}
