cmake_minimum_required(VERSION 3.24)
project(Modlock VERSION 0.1.0 LANGUAGES C CXX)

set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
set(CMAKE_POSITION_INDEPENDENT_CODE ON)
# scripts/lint-cc.ts reads the compile database.
set(CMAKE_EXPORT_COMPILE_COMMANDS ON)
set(BUILD_SHARED_LIBS OFF)
include(GNUInstallDirs)
# Installed programs find the SDK's shared libraries beside themselves and in
# the library directory GNUInstallDirs chose, which is lib64 on some
# distributions and lib/<triplet> on others, so the path is derived from it.
file(RELATIVE_PATH modlock_bin_to_lib
  ${CMAKE_INSTALL_FULL_BINDIR} ${CMAKE_INSTALL_FULL_LIBDIR})
if(APPLE)
  set(CMAKE_INSTALL_RPATH "@loader_path;@loader_path/${modlock_bin_to_lib}")
elseif(UNIX)
  set(CMAKE_INSTALL_RPATH "$ORIGIN;$ORIGIN/${modlock_bin_to_lib}")
endif()
include(CMakePackageConfigHelpers)
include(CTest)

include(cmake/deps.cmake)

# modlock_embed writes a source that defines symbol, a std::string_view over
# file's bytes. They go in as a byte array: MSVC refuses a string literal over
# 16 KB.
function(modlock_embed file namespace symbol source)
  file(READ ${file} bytes HEX)
  string(REGEX REPLACE "(..)" "'\\\\x\\1'," bytes "${bytes}")
  configure_file(cmake/embedded_data.cc.in ${source} @ONLY)
  set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS ${file})
endfunction()

# The SDK carries every generated message and every source under src/, except
# the host executable, the signature checker and the code of other platforms.
file(GLOB_RECURSE MODLOCK_SDK_SOURCES RELATIVE ${CMAKE_CURRENT_SOURCE_DIR} CONFIGURE_DEPENDS
  src/*.cc)
list(FILTER MODLOCK_SDK_SOURCES EXCLUDE REGEX
  "^src/(host_app|sigcheck|gameinterop/windows|gameinterop/unsupported)/")

# The SDK embeds the game data file so every program starts with its
# signatures; modlock-host replaces them with the copy installed beside it.
set(game_signatures ${CMAKE_CURRENT_BINARY_DIR}/src/gameinterop/game_signatures_data.cc)
modlock_embed(data/game_signatures.txtpb modlock::gameinterop kBuiltInGameSignatures
  ${game_signatures})
configure_file(data/game_signatures.txtpb game_signatures.txtpb COPYONLY)
list(APPEND MODLOCK_SDK_SOURCES ${game_signatures})

# The mod runtime brings Wasmtime and the step modules that share its cache.
set(MODLOCK_WASM_SOURCES ${MODLOCK_SDK_SOURCES})
list(FILTER MODLOCK_WASM_SOURCES INCLUDE REGEX "^src/wasm/")
list(FILTER MODLOCK_WASM_SOURCES EXCLUDE REGEX "\\.pb\\.cc$")
if(MODLOCK_WASM_SOURCES)
  include(cmake/wasmtime.cmake)
  set(hero_builds ${CMAKE_CURRENT_BINARY_DIR}/src/wasm/hero_builds_data.cc)
  modlock_embed(data/hero_builds.txtpb modlock::wasm kBuiltInHeroBuilds ${hero_builds})
  list(APPEND MODLOCK_SDK_SOURCES ${hero_builds})
else()
  list(FILTER MODLOCK_SDK_SOURCES EXCLUDE REGEX "^src/step/step_module\\.cc$")
endif()

# The host's loader and console helpers are part of the SDK, because the engine
# host drives them; the rest of src/host_app is the executable.
file(GLOB MODLOCK_HOST_SOURCES CONFIGURE_DEPENDS src/host_app/*.cc)
set(MODLOCK_HOST_SDK_SOURCES ${MODLOCK_HOST_SOURCES})
list(FILTER MODLOCK_HOST_SDK_SOURCES INCLUDE REGEX "/(game_paths|stdio_guard)\\.cc$")
if(MODLOCK_HOST_SOURCES)
  list(REMOVE_ITEM MODLOCK_HOST_SOURCES ${MODLOCK_HOST_SDK_SOURCES})
  list(APPEND MODLOCK_SDK_SOURCES ${MODLOCK_HOST_SDK_SOURCES})
else()
  list(FILTER MODLOCK_SDK_SOURCES EXCLUDE REGEX "^src/engine_host\\.cc$")
  if(WIN32)
    list(FILTER MODLOCK_SDK_SOURCES EXCLUDE REGEX "^src/net/listen_boot\\.cc$")
  endif()
endif()

add_library(modlock_sdk SHARED ${MODLOCK_SDK_SOURCES})
add_library(modlock::sdk ALIAS modlock_sdk)
set_target_properties(modlock_sdk PROPERTIES EXPORT_NAME sdk)
target_include_directories(modlock_sdk PUBLIC
  $<BUILD_INTERFACE:${CMAKE_CURRENT_SOURCE_DIR}/include>
  $<BUILD_INTERFACE:${CMAKE_CURRENT_SOURCE_DIR}>
  $<BUILD_INTERFACE:${CMAKE_CURRENT_BINARY_DIR}/include>
  $<INSTALL_INTERFACE:${CMAKE_INSTALL_INCLUDEDIR}>
  PRIVATE ${CMAKE_CURRENT_SOURCE_DIR}/src)
target_link_libraries(modlock_sdk PUBLIC protobuf::libprotobuf
  PRIVATE utf8_validity ${CMAKE_DL_LIBS})
if(MODLOCK_WASM_SOURCES)
  target_link_libraries(modlock_sdk PRIVATE wasmtime::wasmtime)
endif()
target_compile_features(modlock_sdk PUBLIC cxx_std_23)
target_compile_definitions(modlock_sdk PRIVATE MODLOCK_BUILDING_SDK)
if(MSVC)
  target_compile_options(modlock_sdk PUBLIC /FImodlock/export.h PRIVATE /EHs-c-)
else()
  target_compile_options(modlock_sdk PUBLIC -include modlock/export.h PRIVATE -fno-exceptions)
endif()

# Windows is the one platform with a game to load and hook.
if(WIN32)
  file(GLOB windows_sources CONFIGURE_DEPENDS
    src/gameinterop/windows/*.cc src/host_app/windows/*.cc)
  target_sources(modlock_sdk PRIVATE ${windows_sources}
    third_party/safetyhook/safetyhook.cpp third_party/safetyhook/Zydis.c)
  target_include_directories(modlock_sdk SYSTEM PRIVATE third_party/safetyhook)
  target_compile_definitions(modlock_sdk PRIVATE WIN32_LEAN_AND_MEAN NOMINMAX)
  target_link_libraries(modlock_sdk PRIVATE ws2_32 psapi)
  # The native memory guard uses __try and __except, which Clang accepts only
  # with Microsoft extensions.
  if(NOT MSVC)
    set_source_files_properties(src/gameinterop/windows/native_memory.cc
      PROPERTIES COMPILE_OPTIONS -fms-extensions)
  endif()
else()
  file(GLOB unsupported_sources CONFIGURE_DEPENDS src/gameinterop/unsupported/*.cc)
  target_sources(modlock_sdk PRIVATE ${unsupported_sources})
endif()
if(MINGW)
  target_sources(modlock_sdk PRIVATE cmake/zig-dll-exports.cc)
endif()

# Quake movement must compute the same result on every platform its tests run
# on, so its arithmetic is strict IEEE with no fused multiply-add.
file(GLOB modlock_quake_sources CONFIGURE_DEPENDS src/quake/*.cc)
if(MSVC)
  set_source_files_properties(${modlock_quake_sources} PROPERTIES COMPILE_OPTIONS /fp:strict)
else()
  set_source_files_properties(${modlock_quake_sources} PROPERTIES COMPILE_OPTIONS -ffp-contract=off)
endif()

if(MODLOCK_HOST_SOURCES)
  add_executable(modlock-host ${MODLOCK_HOST_SOURCES}
    src/host_app/control/control.pb.cc
    src/host_app/dump/dump.pb.cc)
  target_include_directories(modlock-host PRIVATE src)
  target_link_libraries(modlock-host PRIVATE modlock::sdk)
  if(WIN32)
    target_link_libraries(modlock-host PRIVATE ws2_32)
    # The manifest makes UTF-8 the process code page. MSVC embeds a .manifest
    # source; Zig embeds a .manifest named on its link line.
    set(modlock_host_manifest ${CMAKE_CURRENT_SOURCE_DIR}/src/host_app/windows/modlock-host.manifest)
    if(MSVC)
      target_sources(modlock-host PRIVATE ${modlock_host_manifest})
    else()
      target_link_options(modlock-host PRIVATE ${modlock_host_manifest})
      set_property(TARGET modlock-host APPEND PROPERTY LINK_DEPENDS ${modlock_host_manifest})
    endif()
  endif()
  install(TARGETS modlock-host RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})
endif()
install(FILES data/game_signatures.txtpb DESTINATION ${CMAKE_INSTALL_BINDIR})
if(MODLOCK_WASM_SOURCES)
  if(WIN32)
    install(FILES ${MODLOCK_WASMTIME_LIBRARY} DESTINATION ${CMAKE_INSTALL_BINDIR})
  else()
    install(FILES ${MODLOCK_WASMTIME_LIBRARY} DESTINATION ${CMAKE_INSTALL_LIBDIR})
  endif()
endif()
if(MODLOCK_WASM_SOURCES AND EXISTS ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/boundary.h)
  include(cmake/runtimes.cmake)
endif()

# modlock-sigcheck checks the recorded signatures against game binaries on
# disk; it runs on any host, so it carries its own copy of the decoder.
add_executable(modlock-sigcheck src/sigcheck/main.cc third_party/safetyhook/Zydis.c)
target_include_directories(modlock-sigcheck PRIVATE src)
target_include_directories(modlock-sigcheck SYSTEM PRIVATE third_party/safetyhook)
target_link_libraries(modlock-sigcheck PRIVATE modlock::sdk)
install(TARGETS modlock-sigcheck RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})

# The SDK's identity covers its source revision and every public header.
if(NOT MODLOCK_REVISION)
  execute_process(COMMAND git rev-parse HEAD
    WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR}
    OUTPUT_VARIABLE MODLOCK_REVISION OUTPUT_STRIP_TRAILING_WHITESPACE COMMAND_ERROR_IS_FATAL ANY)
endif()
string(LENGTH "${MODLOCK_REVISION}" MODLOCK_REVISION_LENGTH)
if(NOT MODLOCK_REVISION_LENGTH EQUAL 40 OR NOT MODLOCK_REVISION MATCHES "^[0-9a-f]+$")
  message(FATAL_ERROR "MODLOCK_REVISION must identify the resolved source commit")
endif()
file(GLOB_RECURSE MODLOCK_HEADERS CONFIGURE_DEPENDS
  ${CMAKE_CURRENT_SOURCE_DIR}/include/*.h ${CMAKE_CURRENT_SOURCE_DIR}/src/*.pb.h)
set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS ${MODLOCK_HEADERS})
set(MODLOCK_INTERFACE_INPUT "")
foreach(header IN LISTS MODLOCK_HEADERS)
  file(SHA256 ${header} digest)
  string(APPEND MODLOCK_INTERFACE_INPUT "${digest}\n")
endforeach()
string(SHA256 MODLOCK_INTERFACE_HASH "${MODLOCK_INTERFACE_INPUT}")
configure_file(cmake/build.h.in include/modlock/build.h @ONLY)

install(TARGETS modlock_sdk EXPORT ModlockTargets
  RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR}
  LIBRARY DESTINATION ${CMAKE_INSTALL_LIBDIR}
  ARCHIVE DESTINATION ${CMAKE_INSTALL_LIBDIR})
install(DIRECTORY include/ DESTINATION ${CMAKE_INSTALL_INCLUDEDIR})
install(DIRECTORY tests/ DESTINATION ${CMAKE_INSTALL_DATADIR}/modlock/testing FILES_MATCHING PATTERN "*.h")
install(DIRECTORY src/ DESTINATION ${CMAKE_INSTALL_INCLUDEDIR}/src FILES_MATCHING PATTERN "*.pb.h")
install(DIRECTORY src/ DESTINATION ${CMAKE_INSTALL_INCLUDEDIR}/github.com/paralin/modlock/src
  FILES_MATCHING PATTERN "*.pb.h")
install(FILES ${CMAKE_CURRENT_BINARY_DIR}/include/modlock/build.h DESTINATION ${CMAKE_INSTALL_INCLUDEDIR}/modlock)
install(EXPORT ModlockTargets NAMESPACE modlock:: DESTINATION ${CMAKE_INSTALL_LIBDIR}/cmake/Modlock)
configure_package_config_file(cmake/ModlockConfig.cmake.in
  ${CMAKE_CURRENT_BINARY_DIR}/ModlockConfig.cmake
  INSTALL_DESTINATION ${CMAKE_INSTALL_LIBDIR}/cmake/Modlock)
write_basic_package_version_file(${CMAKE_CURRENT_BINARY_DIR}/ModlockConfigVersion.cmake
  VERSION ${PROJECT_VERSION} COMPATIBILITY SameMajorVersion)
install(FILES ${CMAKE_CURRENT_BINARY_DIR}/ModlockConfig.cmake
  ${CMAKE_CURRENT_BINARY_DIR}/ModlockConfigVersion.cmake DESTINATION ${CMAKE_INSTALL_LIBDIR}/cmake/Modlock)

if(BUILD_TESTING)
  include(cmake/tests.cmake)
endif()
