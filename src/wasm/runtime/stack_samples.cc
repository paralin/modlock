//go:build deps_only

#include "wasm/runtime/stack_samples.h"

#include <google/protobuf/json/json.h>

#include <algorithm>
#include <map>
#include <optional>
#include <string>
#include <vector>

#include "google/protobuf/struct.pb.h"

namespace modlock::wasm {
namespace {

// Field returns the member name of an object, or null.
const google::protobuf::Value* Field(const google::protobuf::Struct& object, const char* name) {
  const auto found = object.fields().find(name);
  return found == object.fields().end() ? nullptr : &found->second;
}

// Item returns the element at index of an array, or null.
const google::protobuf::Value* Item(const google::protobuf::Value& array, int64_t index) {
  if (!array.has_list_value() || index < 0 || index >= array.list_value().values_size()) {
    return nullptr;
  }
  return &array.list_value().values(static_cast<int>(index));
}

// Next returns the element of array that index holds the number of, or null.
const google::protobuf::Value* Next(const google::protobuf::Value& array,
                                    const google::protobuf::Value* index) {
  return index ? Item(array, static_cast<int64_t>(index->number_value())) : nullptr;
}

// SampleTables are the tables of a profiled thread, in the Firefox profiler's
// processed format: a sample names a stack, a stack a frame and the stack
// outside it, a frame a function, and a function a name.
struct SampleTables {
  const google::protobuf::Value* sampled;
  const google::protobuf::Value* outer;
  const google::protobuf::Value* frame_of;
  const google::protobuf::Value* function_of;
  const google::protobuf::Value* name_of;
  const google::protobuf::Value* names;
};

// Column returns the member name of the table thread keeps under table, or
// null.
const google::protobuf::Value* Column(const google::protobuf::Struct& thread, const char* table,
                                      const char* name) {
  const auto* found = Field(thread, table);
  return found ? Field(found->struct_value(), name) : nullptr;
}

// FindTables finds the first thread's tables in profile, or nothing when one
// is missing.
std::optional<SampleTables> FindTables(const google::protobuf::Struct& profile) {
  const auto* threads = Field(profile, "threads");
  if (!threads || threads->list_value().values().empty()) {
    return std::nullopt;
  }
  const auto& thread = threads->list_value().values(0).struct_value();
  const SampleTables tables{.sampled = Column(thread, "samples", "stack"),
                            .outer = Column(thread, "stackTable", "prefix"),
                            .frame_of = Column(thread, "stackTable", "frame"),
                            .function_of = Column(thread, "frameTable", "func"),
                            .name_of = Column(thread, "funcTable", "name"),
                            .names = Field(thread, "stringArray")};
  if (!tables.sampled || !tables.outer || !tables.frame_of || !tables.function_of ||
      !tables.name_of || !tables.names) {
    return std::nullopt;
  }
  return tables;
}

// NameFrames adds the functions of the stack numbered stack to hot, from the
// innermost out.
void NameFrames(const SampleTables& tables, int64_t stack, profile::HotStack& hot) {
  while (stack >= 0 && hot.frames_size() < static_cast<int>(GuestSampler::kMaxFrames)) {
    const auto* function = Next(*tables.function_of, Item(*tables.frame_of, stack));
    const auto* name = Next(*tables.names, Next(*tables.name_of, function));
    if (name && name->has_string_value()) {
      hot.add_frames()->set_function(name->string_value());
    }
    const auto* outer = Item(*tables.outer, stack);
    stack = outer && outer->has_number_value() ? static_cast<int64_t>(outer->number_value()) : -1;
  }
}

}  // namespace

void StackTally::Add(const profile::HotStack& stack) {
  profile::HotStack key = stack;
  key.set_samples(0);
  auto [at, inserted] = stacks_.try_emplace(key.SerializeAsString(), stack);
  if (!inserted) {
    at->second.set_samples(at->second.samples() + stack.samples());
  }
  total_ += stack.samples();
}

void StackTally::Add(const profile::StackSamples& samples) {
  uint32_t listed = 0;
  for (const auto& stack : samples.stacks()) {
    Add(stack);
    listed += stack.samples();
  }
  // Samples of stacks the sender did not list count toward the total alone.
  total_ += samples.total() > listed ? samples.total() - listed : 0;
}

profile::StackSamples StackTally::Take() {
  std::vector<profile::HotStack*> order;
  for (auto& [key, stack] : stacks_) {
    order.push_back(&stack);
  }
  const size_t top = std::min(order.size(), kTopStacks);
  std::partial_sort(order.begin(), order.begin() + top, order.end(),
                    [](const auto* a, const auto* b) { return a->samples() > b->samples(); });
  profile::StackSamples out;
  out.set_total(total_);
  for (size_t i = 0; i < top; ++i) {
    *out.add_stacks() = std::move(*order[i]);
  }
  stacks_.clear();
  total_ = 0;
  return out;
}

GuestSampler::GuestSampler(const wasmtime::Engine& engine, const wasmtime::Module& module) {
  static char name[] = "mod";
  static const wasm_name_t kName = {.size = 3, .data = name};
  const wasmtime_guestprofiler_modules_t modules[] = {{&kName, module.capi()}};
  // The sampling interval the profile's metadata records.
  constexpr std::chrono::nanoseconds kInterval = std::chrono::milliseconds(10);
  profiler_.reset(wasmtime_guestprofiler_new(engine.capi(), &kName, kInterval.count(), modules, 1));
}

GuestSampler::~GuestSampler() = default;

void GuestSampler::Sample(const wasmtime::Store& store, std::chrono::nanoseconds since) {
  wasmtime_guestprofiler_sample(profiler_.get(), store.capi(),
                                static_cast<uint64_t>(since.count()));
}

profile::StackSamples GuestSampler::Finish() {
  // End the profile, which is JSON.
  wasm_byte_vec_t out{};
  wasmtime_error_t* error = wasmtime_guestprofiler_finish(profiler_.release(), &out);
  if (error) {
    wasmtime_error_delete(error);
    return {};
  }
  const std::string text(out.data, out.size);
  wasm_byte_vec_delete(&out);
  google::protobuf::Struct root;
  if (!google::protobuf::json::JsonStringToMessage(text, &root).ok()) {
    return {};
  }
  const auto tables = FindTables(root);
  if (!tables) {
    return {};
  }

  // Count the samples of each stack, then name its functions.
  std::map<int64_t, uint32_t> counts;
  for (const auto& value : tables->sampled->list_value().values()) {
    if (value.has_number_value()) {
      ++counts[static_cast<int64_t>(value.number_value())];
    }
  }
  profile::StackSamples result;
  for (const auto& [stack, count] : counts) {
    auto* hot = result.add_stacks();
    hot->set_samples(count);
    result.set_total(result.total() + count);
    NameFrames(*tables, stack, *hot);
  }
  return result;
}

}  // namespace modlock::wasm
