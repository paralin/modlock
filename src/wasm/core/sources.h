#pragma once

#include <algorithm>
#include <vector>

namespace modlock::wasm {

// Sources is the set of one kind of source a host-wide hook reads, in the
// order they registered. Such a hook serves every running mod at once: a
// mod's module registers while it lives, so the hook depends on what it reads
// and never on the game that holds it. Everything runs on the engine thread.
template <typename Source>
class Sources {
 public:
  Sources() = default;
  Sources(const Sources&) = delete;
  Sources& operator=(const Sources&) = delete;

  // Add registers source until Remove.
  void Add(Source* source) { sources_.push_back(source); }

  void Remove(Source* source) { std::erase(sources_, source); }

  // Contains reports whether source is still registered, as after a call
  // into a mod that may have stopped it.
  bool Contains(const Source* source) const {
    return std::ranges::find(sources_, source) != sources_.end();
  }

  auto begin() const { return sources_.begin(); }

  auto end() const { return sources_.end(); }

 private:
  std::vector<Source*> sources_;
};

// Registration keeps source among sources while it lives. A module declares it
// last, so the hook stops reading the module before its state goes.
template <typename Source>
class Registration {
 public:
  Registration(Sources<Source>& sources, Source* source) : sources_(sources), source_(source) {
    sources_.Add(source_);
  }

  ~Registration() { sources_.Remove(source_); }

  Registration(const Registration&) = delete;
  Registration& operator=(const Registration&) = delete;

 private:
  Sources<Source>& sources_;
  Source* source_;
};

}  // namespace modlock::wasm
