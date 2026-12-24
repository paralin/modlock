# Abseil and the protobuf fork, resolved from the Go modules go.mod pins or from
# vendor/.
set(ABSL_PROPAGATE_CXX_STD ON)
set(ABSL_BUILD_TESTING OFF)
set(ABSL_ENABLE_INSTALL ON)
set(ABSL_MSVC_STATIC_RUNTIME OFF)
set(protobuf_BUILD_TESTS OFF)
option(protobuf_BUILD_PROTOC_BINARIES "Build the optional native schema compiler" OFF)
if(CMAKE_CROSSCOMPILING)
  set(protobuf_BUILD_PROTOC_BINARIES OFF CACHE BOOL "" FORCE)
endif()
set(protobuf_BUILD_LIBUPB ${protobuf_BUILD_PROTOC_BINARIES})
set(protobuf_BUILD_SHARED_LIBS ON)
set(protobuf_INSTALL ON)
set(protobuf_MSVC_STATIC_RUNTIME OFF)
set(protobuf_ABSL_PROVIDER "module")

# Go is looked up on every configure rather than cached, so a build directory
# survives Go moving to another path.
find_program(MODLOCK_GO go NO_CACHE)

function(modlock_resolve_module name out)
  if(EXISTS ${CMAKE_CURRENT_SOURCE_DIR}/vendor/${name})
    set(${out} ${CMAKE_CURRENT_SOURCE_DIR}/vendor/${name} PARENT_SCOPE)
    return()
  endif()
  if(NOT MODLOCK_GO)
    return()
  endif()
  execute_process(
    COMMAND ${MODLOCK_GO} list -m -f {{.Dir}} ${name}
    WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR}
    OUTPUT_VARIABLE resolved
    OUTPUT_STRIP_TRAILING_WHITESPACE
    ERROR_QUIET
    RESULT_VARIABLE result
  )
  if(result EQUAL 0 AND EXISTS ${resolved})
    set(${out} ${resolved} PARENT_SCOPE)
  endif()
endfunction()

modlock_resolve_module(github.com/aperturerobotics/abseil-cpp MODLOCK_ABSEIL_DIR)
modlock_resolve_module(github.com/aperturerobotics/protobuf MODLOCK_PROTOBUF_DIR)
if(NOT MODLOCK_ABSEIL_DIR OR NOT MODLOCK_PROTOBUF_DIR)
  message(FATAL_ERROR
    "Cannot locate the aperturerobotics protobuf fork / abseil mirror. "
    "Run 'go mod download github.com/aperturerobotics/protobuf "
    "github.com/aperturerobotics/abseil-cpp' (Go required), or populate "
    "vendor/.")
endif()
message(STATUS "abseil: ${MODLOCK_ABSEIL_DIR}")
message(STATUS "protobuf fork: ${MODLOCK_PROTOBUF_DIR}")

# Abseil is one shared library on Windows and Linux. Linked statically, each
# of libprotobuf and the SDK would carry its own copy, and two copies in one
# process disagree on global state such as the hash seed, so a map filled by
# one cannot be read by the other.
if(NOT APPLE)
  set(BUILD_SHARED_LIBS ON)
  set(ABSL_BUILD_MONOLITHIC_SHARED_LIBS ON)
endif()
add_subdirectory(${MODLOCK_ABSEIL_DIR} build-deps/abseil)
set(BUILD_SHARED_LIBS OFF)
if(MINGW)
  # The upstream monolithic list includes this Windows input only under MSVC.
  target_sources(abseil_dll PRIVATE cmake/zig-dll-exports.cc
    ${MODLOCK_ABSEIL_DIR}/absl/time/internal/cctz/src/time_zone_name_win.cc)
  # Abseil's Windows CPU detection reads XCR0 with _xgetbv, which MSVC always
  # allows but clang allows only with xsave enabled. The flag permits that
  # explicit intrinsic and never makes the compiler emit xsave instructions
  # on its own, so the DLL still runs on every x86-64 CPU.
  target_compile_options(abseil_dll PRIVATE -mxsave)
endif()
set(utf8_range_ENABLE_TESTS OFF)
set(utf8_range_ENABLE_INSTALL ON)
file(READ ${MODLOCK_PROTOBUF_DIR}/version.json protobuf_versions)
string(JSON protobuf_series MEMBER "${protobuf_versions}" 0)
string(JSON protobuf_VERSION GET "${protobuf_versions}" ${protobuf_series} protoc_version)
add_subdirectory(${MODLOCK_PROTOBUF_DIR}/third_party/utf8_range build-deps/utf8_range)
target_include_directories(utf8_range PUBLIC
  $<BUILD_INTERFACE:${MODLOCK_PROTOBUF_DIR}/third_party/utf8_range>
  $<INSTALL_INTERFACE:${CMAKE_INSTALL_INCLUDEDIR}>)
add_subdirectory(${MODLOCK_PROTOBUF_DIR} build-deps/protobuf)
if(MINGW)
  # Imported DLL data cannot initialize protobuf's constinit parse tables.
  # Keep the same dynamic-initialization mode in the runtime and its consumers.
  target_compile_options(libprotobuf PUBLIC -U__cpp_constinit)
  target_sources(libprotobuf PRIVATE cmake/zig-dll-exports.cc)
endif()
