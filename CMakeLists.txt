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
include(cmake/wasmtime.cmake)

# The SDK embeds the game data file so every program starts with its
# signatures; modlock-host replaces them with the copy installed beside it.
# It goes in as a byte array: MSVC refuses a string literal over 16 KB.
file(READ data/game_signatures.txtpb MODLOCK_GAME_SIGNATURES HEX)
string(REGEX REPLACE "(..)" "'\\\\x\\1'," MODLOCK_GAME_SIGNATURES "${MODLOCK_GAME_SIGNATURES}")
configure_file(cmake/game_signatures_data.cc.in src/gameinterop/game_signatures_data.cc @ONLY)
configure_file(data/game_signatures.txtpb game_signatures.txtpb COPYONLY)

# The hero builds embed the same way.
file(READ data/hero_builds.txtpb MODLOCK_HERO_BUILDS HEX)
string(REGEX REPLACE "(..)" "'\\\\x\\1'," MODLOCK_HERO_BUILDS "${MODLOCK_HERO_BUILDS}")
configure_file(cmake/hero_builds_data.cc.in src/wasm/hero_builds_data.cc @ONLY)

# The SDK carries every generated message beside its code under src/, except
# the host executable's own control and dump messages.
file(GLOB_RECURSE MODLOCK_SDK_PROTO_SOURCES CONFIGURE_DEPENDS src/*.pb.cc)
list(FILTER MODLOCK_SDK_PROTO_SOURCES EXCLUDE REGEX "/src/host_app/")
add_library(modlock_sdk SHARED
  src/camera/camera_path.cc
  src/engine_host.cc
  src/plugin_library.cc
  src/gameinterop/abilities/ability_charge_limit.cc
  src/gameinterop/abilities/ability_cooldown.cc
  src/gameinterop/abilities/ability_creation.cc
  src/gameinterop/abilities/ability_definitions.cc
  src/gameinterop/abilities/ability_input_hook.cc
  src/gameinterop/abilities/ability_modifier.cc
  src/gameinterop/abilities/ability_owner_guard.cc
  src/gameinterop/abilities/ability_slots.cc
  src/gameinterop/abilities/item_quality.cc
  src/gameinterop/abilities/modifier_slots.cc
  src/gameinterop/abilities/modifier_states.cc
  src/gameinterop/abilities/purchase_hook.cc
  src/gameinterop/combat/combat_event_decoders.cc
  src/gameinterop/combat/combat_events.cc
  src/gameinterop/combat/free_for_all_relations.cc
  src/gameinterop/combat/hero_pair.cc
  src/gameinterop/combat/native_damage.cc
  src/gameinterop/combat/native_trace.cc
  src/gameinterop/combat/own_shot_guard.cc
  src/gameinterop/combat/projectile_impact_hook.cc
  src/gameinterop/combat/stamina_observer.cc
  src/gameinterop/entities/entity_abi.cc
  src/gameinterop/entities/entity_dynamics.cc
  src/gameinterop/entities/entity_list.cc
  src/gameinterop/entities/keyvalues.cc
  src/gameinterop/entities/schema.cc
  src/gameinterop/entities/world_entities.cc
  src/gameinterop/entities/world_entities_restore.cc
  src/gameinterop/entities/world_entities_spawn.cc
  src/gameinterop/input/client_command_hook.cc
  src/gameinterop/input/command_hook.cc
  src/gameinterop/input/movement_hook.cc
  src/gameinterop/messages/native_chat_hook.cc
  src/gameinterop/messages/native_effect_filter.cc
  src/gameinterop/messages/native_network_messages.cc
  src/gameinterop/messages/native_ping_filter.cc
  src/gameinterop/messages/native_post_filter.cc
  src/gameinterop/messages/native_user_messages.cc
  src/gameinterop/messages/sound_events.cc
  src/gameinterop/messages/voice_hook.cc
  src/gameinterop/modules/enumerators.cc
  src/gameinterop/modules/game_data.cc
  src/gameinterop/modules/game_signatures.cc
  src/gameinterop/modules/game_symbols.cc
  src/gameinterop/modules/signature.cc
  src/gameinterop/modules/thunk_owner.cc
  src/gameinterop/modules/virtual_slots.cc
  src/gameinterop/modules/vtable_slot_hook.cc
  src/gameinterop/pawn/pawn_functions.cc
  src/gameinterop/pawn/pawn_observer.cc
  src/gameinterop/pawn/pawn_observer_abilities.cc
  src/gameinterop/pawn/pawn_observer_ability_changes.cc
  src/gameinterop/pawn/pawn_observer_camera.cc
  src/gameinterop/pawn/pawn_observer_freeze.cc
  src/gameinterop/pawn/pawn_observer_items.cc
  src/gameinterop/pawn/pawn_observer_layout.cc
  src/gameinterop/pawn/pawn_observer_players.cc
  src/gameinterop/pawn/pawn_observer_pose.cc
  src/gameinterop/pawn/pawn_observer_restore.cc
  src/gameinterop/pawn/pawn_observer_sample.cc
  src/gameinterop/pawn/pawn_observer_seams.cc
  src/gameinterop/pawn/pawn_observer_selection.cc
  src/gameinterop/pawn/pawn_observer_souls.cc
  src/gameinterop/pawn/pawn_observer_stamina.cc
  src/gameinterop/pawn/setpawn_observe.cc
  src/gameinterop/pawn/teleport_pawn_control.cc
  src/gameinterop/players/bot_creation.cc
  src/gameinterop/players/bot_difficulty_definitions.cc
  src/gameinterop/players/bot_hero_guard.cc
  src/gameinterop/players/connection_tracker.cc
  src/gameinterop/players/hero_definitions.cc
  src/gameinterop/players/hero_initialization.cc
  src/gameinterop/players/player_selection.cc
  src/gameinterop/players/player_squads.cc
  src/gameinterop/players/respawn_guard.cc
  src/gameinterop/players/vacated_seats.cc
  src/gameinterop/server/client_convar_queries.cc
  src/gameinterop/server/console_variables.cc
  src/gameinterop/server/engine_server.cc
  src/gameinterop/server/frame_hook.cc
  src/gameinterop/server/frame_timing.cc
  src/gameinterop/server/rl_bridge.cc
  src/gameinterop/server/full_updates.cc
  src/gameinterop/server/game_rules.cc
  src/gameinterop/server/match_clock.cc
  src/gameinterop/server/server_addons.cc
  src/gameinterop/server/startup_server_probe.cc
  src/gameinterop/server/team_fields.cc
  src/gameinterop/server/team_views.cc
  src/gameinterop/server/transmit_hook.cc
  src/gameinterop/server/view_origin_hook.cc
  ${CMAKE_CURRENT_BINARY_DIR}/src/gameinterop/game_signatures_data.cc
  src/host.cc
  src/host_app/game_paths.cc
  src/host_app/stdio_guard.cc
  src/net/listen_boot.cc
  src/quake/bsp_world.cc
  src/quake/collision_hull.cc
  src/quake/collision_scene.cc
  src/quake/movement.cc
  src/quake/player_movement.cc
  src/render/world_effect_game_factory.cc
  src/render/world_text_game_factory.cc
  src/step/digest.cc
  src/step/step_module.cc
  src/wasm/runtime/instance.cc
  src/wasm/runtime/module_cache.cc
  src/wasm/runtime/stack_samples.cc
  src/wasm/runtime/runtime.cc
  src/wasm/definitions/definition_changes.cc
  src/wasm/definitions/definition_entries.cc
  src/wasm/definitions/definition_paths.cc
  src/wasm/game/game.cc
  src/wasm/game/game_services_voice.cc
  src/wasm/heroes/hero_abilities.cc
  src/wasm/heroes/hero_item_quality.cc
  src/wasm/heroes/hero_builds.cc
  ${CMAKE_CURRENT_BINARY_DIR}/src/wasm/hero_builds_data.cc
  src/wasm/game/match.cc
  src/wasm/fields/entity_fields.cc
  src/wasm/fields/field_storage.cc
  src/wasm/modifiers/modifier_masks.cc
  src/wasm/players/roster.cc
  src/wasm/world/world.cc
  src/wasm/world/world_entity_calls.cc
  src/wasm/world/world_objects.cc
  src/wasm/world/world_units.cc
  src/wasm/players/apart_players.cc
  src/wasm/fields/fields.cc
  src/wasm/modifiers/modifier_holds.cc
  src/wasm/heroes/heroes.cc
  src/wasm/camera/camera.cc
  src/wasm/camera/camera_entity.cc
  src/wasm/camera/camera_operations.cc
  src/wasm/movement/hero_movement.cc
  src/wasm/movement/step_model.cc
  src/wasm/input/input.cc
  src/wasm/combat/projectiles.cc
  src/wasm/restores/restores.cc
  src/wasm/seating/seating.cc
  src/wasm/effects/voice.cc
  src/wasm/effects/cues.cc
  src/wasm/effects/effects.cc
  src/wasm/effects/effects_combat.cc
  src/wasm/profile/call_profile.cc
  src/wasm/plugin/service_calls.cc
  src/wasm/plugin/stand_in_calls.cc
  src/wasm/plugin/worker.cc
  src/wasm/core/console_lines.cc
  src/wasm/core/console_queue.cc
  src/wasm/core/entity_rules.cc
  src/wasm/game/game_services.cc
  src/wasm/game/game_services_input.cc
  src/wasm/restores/hero_restore.cc
  src/wasm/players/attendance.cc
  src/wasm/controllers/controller_table.cc
  src/wasm/input/input_changes.cc
  src/wasm/world/visibility.cc
  src/wasm/restores/npc_restore.cc
  src/wasm/ui/client_text.cc
  src/wasm/ui/ui.cc
  src/wasm/ui/ui_check.cc
  src/wasm/ui/ui_documents.cc
  src/wasm/ui/ui_locales.cc
  src/wasm/ui/ui_reports.cc
  src/wasm/settings/settings.cc
  src/wasm/metrics/metrics.cc
  src/wasm/settings/file_settings.cc
  src/wasm/core/files.cc
  src/wasm/ui/locales.cc
  src/wasm/plugin/build.cc
  src/wasm/players/player_scope.cc
  src/wasm/movement/step_table.cc
  src/wasm/combat/combat_queue.cc
  src/wasm/definitions/definition_tuning.cc
  src/wasm/plugin/handoff_state.cc
  src/wasm/core/mod_log.cc
  src/wasm/plugin/mods.cc
  src/wasm/plugin/plugin_game.cc
  src/wasm/plugin/restart_offer.cc
  src/wasm/plugin/skipped_frames.cc
  src/wasm/plugin/wasm_plugin.cc
  src/wasm/plugin/wasm_plugin_calls.cc
  src/wasm/plugin/wasm_plugin_combat.cc
  src/wasm/plugin/wasm_plugin_events.cc
  src/wasm/plugin/wasm_plugin_players.cc
  src/wasm/plugin/wasm_plugin_restart.cc
  src/wasm/plugin/wasm_plugin_ui.cc
  src/wasm/plugin/wasm_host.cc
  src/wasm/rl/rl_actor_service.cc
  ${MODLOCK_SDK_PROTO_SOURCES}
)
add_library(modlock::sdk ALIAS modlock_sdk)
if(MINGW)
  # Imported DLL data cannot initialize protobuf's constinit parse tables.
  # Keep the same dynamic-initialization mode in the runtime and its consumers.
  target_compile_options(libprotobuf PUBLIC -U__cpp_constinit)
  target_sources(libprotobuf PRIVATE cmake/zig-dll-exports.cc)
  target_sources(modlock_sdk PRIVATE cmake/zig-dll-exports.cc)
endif()
set_target_properties(modlock_sdk PROPERTIES EXPORT_NAME sdk)
target_include_directories(modlock_sdk PUBLIC
  $<BUILD_INTERFACE:${CMAKE_CURRENT_SOURCE_DIR}/include>
  $<BUILD_INTERFACE:${CMAKE_CURRENT_SOURCE_DIR}>
  $<BUILD_INTERFACE:${CMAKE_CURRENT_BINARY_DIR}/include>
  $<INSTALL_INTERFACE:${CMAKE_INSTALL_INCLUDEDIR}>
  PRIVATE ${CMAKE_CURRENT_SOURCE_DIR}/src)
target_link_libraries(modlock_sdk PUBLIC protobuf::libprotobuf PRIVATE utf8_validity wasmtime::wasmtime)
target_compile_features(modlock_sdk PUBLIC cxx_std_23)
target_compile_definitions(modlock_sdk PRIVATE MODLOCK_BUILDING_SDK)
if(MSVC)
  target_compile_options(modlock_sdk PUBLIC /FImodlock/export.h)
  target_compile_options(modlock_sdk PRIVATE /EHs-c-)
else()
  target_compile_options(modlock_sdk PUBLIC -include modlock/export.h)
  target_compile_options(modlock_sdk PRIVATE -fno-exceptions)
  # A source that defines a public function without its header leaves
  # MODLOCK_API off it, and the Windows library then does not export it. So a
  # function no header declares must be local to its source.
  target_compile_options(modlock_sdk PRIVATE
    $<$<COMPILE_LANG_AND_ID:CXX,Clang,AppleClang>:-Werror=missing-prototypes>
    $<$<COMPILE_LANG_AND_ID:CXX,GNU>:-Werror=missing-declarations>)
endif()

if(WIN32)
  target_sources(modlock_sdk PRIVATE
    src/gameinterop/modules/windows/mapped_module_image.cc
    src/gameinterop/modules/windows/native_memory.cc
    src/host_app/windows/engine_log.cc
    src/host_app/windows/import_patch.cc
    src/host_app/windows/vconsole_port.cc
    src/host_app/windows/windows_module_loader.cc
    third_party/safetyhook/safetyhook.cpp
    third_party/safetyhook/Zydis.c)
  target_include_directories(modlock_sdk SYSTEM PRIVATE third_party/safetyhook)
  if(NOT MSVC)
    set_source_files_properties(third_party/safetyhook/safetyhook.cpp
      PROPERTIES COMPILE_OPTIONS -Wno-missing-prototypes)
  endif()
  target_compile_definitions(modlock_sdk PRIVATE WIN32_LEAN_AND_MEAN NOMINMAX)
  target_link_libraries(modlock_sdk PRIVATE ws2_32 psapi)
  # The native memory guard uses __try and __except, which Clang accepts only
  # with Microsoft extensions.
  if(NOT MSVC)
    set_source_files_properties(src/gameinterop/modules/windows/native_memory.cc
      PROPERTIES COMPILE_OPTIONS -fms-extensions)
  endif()
else()
  target_sources(modlock_sdk PRIVATE
    src/gameinterop/modules/unsupported/mapped_module_image.cc
    src/gameinterop/modules/unsupported/native_memory.cc)
endif()

target_link_libraries(modlock_sdk PRIVATE ${CMAKE_DL_LIBS})

# Quake movement must compute the same result on every platform its tests run
# on, so its arithmetic is strict IEEE with no fused multiply-add.
set(modlock_quake_sources
  src/quake/bsp_world.cc
  src/quake/collision_hull.cc
  src/quake/collision_scene.cc
  src/quake/movement.cc
  src/quake/player_movement.cc)
if(MSVC)
  set_source_files_properties(${modlock_quake_sources} PROPERTIES COMPILE_OPTIONS /fp:strict)
else()
  set_source_files_properties(${modlock_quake_sources} PROPERTIES COMPILE_OPTIONS -ffp-contract=off)
endif()

add_executable(modlock-host
  src/host_app/control_link.cc
  src/host_app/fixtures.cc
  src/host_app/game_dump/game_dump.cc
  src/host_app/game_dump/game_dump_console.cc
  src/host_app/game_dump/game_dump_entities.cc
  src/host_app/game_dump/game_dump_schemas.cc
  src/host_app/game_dump/world_dump.cc
  src/host_app/host_run.cc
  src/host_app/main.cc
  src/host_app/options.cc
  src/host_app/packet_socket.cc
  src/host_app/score_connections.cc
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
install(FILES data/game_signatures.txtpb DESTINATION ${CMAKE_INSTALL_BINDIR})
if(WIN32)
  install(FILES ${MODLOCK_WASMTIME_LIBRARY} DESTINATION ${CMAKE_INSTALL_BINDIR})
else()
  install(FILES ${MODLOCK_WASMTIME_LIBRARY} DESTINATION ${CMAKE_INSTALL_LIBDIR})
endif()

# Luau mods run on Luau, compiled for WASI by wasi-sdk because Luau raises its
# errors as C++ exceptions, which need the WebAssembly exception handling
# proposal and its unwinder.
include(FetchContent)
cmake_host_system_information(RESULT host_os QUERY OS_NAME)
string(TOLOWER "${CMAKE_HOST_SYSTEM_PROCESSOR}" host_arch)
if(host_arch MATCHES "^(arm64|aarch64)$")
  set(host_arch arm64)
else()
  set(host_arch x86_64)
endif()
if(host_os STREQUAL "macOS")
  set(wasi_sdk_platform ${host_arch}-macos)
elseif(host_os STREQUAL "Windows")
  set(wasi_sdk_platform ${host_arch}-windows)
else()
  set(wasi_sdk_platform ${host_arch}-linux)
endif()
set(wasi_sdk_hashes
  arm64-linux f7e243dff54d60bcc576e94d6166b69f410f2500ae4a9ceef34315be10e77971
  arm64-macos 9c59398106b417f8f14913380fdf0097a8cc0ff4af9eb3ce0065a859e88d49e9
  arm64-windows 45e1c71f3e965621e7b98ebe1d37b0e4b1f77f3e8072113ffb4534e67b1a4b7c
  x86_64-linux b761e3a0721dbae9c09a0059e5fdb2bf917d1b4a8a7b430fb3b5aafb0984b2c4
  x86_64-macos 87d27fa8adc68dee59bfbf2e22a6d34ef717c34d6bf1d8af2a56fc929d9ce0eb
  x86_64-windows cccb5c323a9b34f0349a9b09e8804a0a7632c68c3310f4b5f437ed57d7e71d8f)
list(FIND wasi_sdk_hashes ${wasi_sdk_platform} wasi_sdk_index)
math(EXPR wasi_sdk_index "${wasi_sdk_index} + 1")
list(GET wasi_sdk_hashes ${wasi_sdk_index} wasi_sdk_hash)
# Every download sets INACTIVITY_TIMEOUT: without it a transfer that stops
# sending bytes waits forever, while a timed-out transfer fails with a code
# the download step retries.
FetchContent_Declare(wasi_sdk
  URL https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-34/wasi-sdk-34.0-${wasi_sdk_platform}.tar.gz
  URL_HASH SHA256=${wasi_sdk_hash}
  INACTIVITY_TIMEOUT 60
  SOURCE_SUBDIR none)
FetchContent_Declare(luau
  URL https://github.com/luau-lang/luau/archive/refs/tags/0.741.tar.gz
  URL_HASH SHA256=deee653d0f5971b809ef67f50dbe8109ad369d7575e344cfe2013774fed2f4c6
  INACTIVITY_TIMEOUT 60
  SOURCE_SUBDIR none)
FetchContent_MakeAvailable(wasi_sdk luau)
set(luau_parts Common Ast Bytecode Compiler VM)
set(luau_sources ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/luau/runtime.cc)
set(luau_includes)
foreach(part IN LISTS luau_parts)
  file(GLOB part_sources ${luau_SOURCE_DIR}/${part}/src/*.cpp)
  list(APPEND luau_sources ${part_sources})
  list(APPEND luau_includes -I${luau_SOURCE_DIR}/${part}/include)
endforeach()
set(luau_wasm ${CMAKE_CURRENT_BINARY_DIR}/luau.wasm)
add_custom_command(OUTPUT ${luau_wasm}
  COMMAND ${wasi_sdk_SOURCE_DIR}/bin/clang++ --target=wasm32-wasip1 -std=c++20 -O2 -s
    -fwasm-exceptions -mllvm -wasm-use-legacy-eh=false -mexec-model=reactor
    -D_WASI_EMULATED_PROCESS_CLOCKS -Wno-c23-extensions ${luau_includes}
    -Wl,-z,stack-size=2097152
    -o ${luau_wasm} ${luau_sources} -lunwind -lwasi-emulated-process-clocks
  DEPENDS ${luau_sources} ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/boundary.h
    ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/luau/prelude.luau
  COMMENT "Compiling the Luau runtime")
add_custom_target(luau_runtime ALL DEPENDS ${luau_wasm})
install(FILES ${luau_wasm} DESTINATION ${CMAKE_INSTALL_BINDIR})
install(FILES ${luau_SOURCE_DIR}/LICENSE.txt DESTINATION ${CMAKE_INSTALL_BINDIR}
  RENAME luau-LICENSE)

# TypeScript and JavaScript mods run on QuickJS, compiled for WASI by the same
# wasi-sdk. modlock-host loads it from beside the executable, where the build
# and the install both put it.
FetchContent_Declare(quickjs_ng
  URL https://github.com/quickjs-ng/quickjs/archive/refs/tags/v0.17.0.tar.gz
  URL_HASH SHA256=559bc4c420475e55c7ab4510adbc562f55d7524d75e8e89d79ce4bb02f5687d9
  INACTIVITY_TIMEOUT 60
  SOURCE_SUBDIR none)
FetchContent_MakeAvailable(quickjs_ng)
set(quickjs_sources
  ${quickjs_ng_SOURCE_DIR}/dtoa.c
  ${quickjs_ng_SOURCE_DIR}/libregexp.c
  ${quickjs_ng_SOURCE_DIR}/libunicode.c
  ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/quickjs/engine.c
  ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/quickjs/ieee754.c
  ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/quickjs/math.c
  ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/quickjs/runtime.c)
set(quickjs_wasm ${CMAKE_CURRENT_BINARY_DIR}/quickjs.wasm)
add_custom_command(OUTPUT ${quickjs_wasm}
  COMMAND ${wasi_sdk_SOURCE_DIR}/bin/clang --target=wasm32-wasip1 -O2 -s -mexec-model=reactor
    -D_GNU_SOURCE -I${quickjs_ng_SOURCE_DIR} -Wl,-z,stack-size=2097152
    -o ${quickjs_wasm} ${quickjs_sources}
  DEPENDS ${quickjs_sources} ${quickjs_ng_SOURCE_DIR}/quickjs.c
    ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/boundary.h
    ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/quickjs/ieee754.h
  COMMENT "Compiling the QuickJS runtime")
add_custom_target(quickjs_runtime ALL DEPENDS ${quickjs_wasm})
install(FILES ${quickjs_wasm} DESTINATION ${CMAKE_INSTALL_BINDIR})
install(FILES ${quickjs_ng_SOURCE_DIR}/LICENSE DESTINATION ${CMAKE_INSTALL_BINDIR}
  RENAME quickjs-LICENSE)
install(FILES ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/quickjs/ieee754.LICENSE
  DESTINATION ${CMAKE_INSTALL_BINDIR} RENAME v8-ieee754-LICENSE)

# Python mods run on CPython for WASI, linked from its published WASI build
# and snapshotted by Wizer after the interpreter starts, so an instance begins
# with Python initialized and reads no files.
if(host_os STREQUAL "Windows")
  set(wasmtime_cli_archive zip)
else()
  set(wasmtime_cli_archive tar.xz)
endif()
string(REPLACE arm64 aarch64 wasmtime_cli_platform ${wasi_sdk_platform})
set(wasmtime_cli_hashes
  aarch64-linux ad5dae562d7463387d55d68222604c8e3f36f8aa3496d8f9d032dabd46059c57
  aarch64-macos 5f277605d254c4592847412eb0d48ddc33e9b098508d9308c745d962874ccb5c
  aarch64-windows 8762c2f2450e4b21034130f158b2ad0a569d57451173f2b732b56257df202e64
  x86_64-linux 867b5220e10a53ede88101008873b8c3904cd17e09190b564e97bd83e1550d8d
  x86_64-macos d6d008feeef8ceb2fd879fd34aef328411d41f69b328fc586c407e8545dcebfc
  x86_64-windows 8b576915ba7ad4dda44ecb9dbba85de86a1c5c2f30f879d5d3324eb8949469e4)
list(FIND wasmtime_cli_hashes ${wasmtime_cli_platform} wasmtime_cli_index)
math(EXPR wasmtime_cli_index "${wasmtime_cli_index} + 1")
list(GET wasmtime_cli_hashes ${wasmtime_cli_index} wasmtime_cli_hash)
FetchContent_Declare(wasmtime_cli
  URL https://github.com/bytecodealliance/wasmtime/releases/download/v${MODLOCK_WASMTIME_VERSION}/wasmtime-v${MODLOCK_WASMTIME_VERSION}-${wasmtime_cli_platform}.${wasmtime_cli_archive}
  URL_HASH SHA256=${wasmtime_cli_hash}
  INACTIVITY_TIMEOUT 60
  SOURCE_SUBDIR none)
set(python_version 3.14.7)
set(python_wasi https://github.com/brettcannon/cpython-wasi-build/releases/download/v${python_version})
FetchContent_Declare(cpython
  URL https://www.python.org/ftp/python/${python_version}/Python-${python_version}.tgz
  URL_HASH SHA256=62859805f6fdf25e2bcbf3fa3217801e1996887ca33e6a2af80674bdfa2dbe07
  INACTIVITY_TIMEOUT 60
  SOURCE_SUBDIR none)
FetchContent_Declare(cpython_wasi_build
  URL ${python_wasi}/_build-python-${python_version}-wasi_sdk-24.zip
  URL_HASH SHA256=a2a9fca77dc47bb9d2b0dd7d04538f8aa188e5f0a87b362fd569c0d024039100
  INACTIVITY_TIMEOUT 60
  SOURCE_SUBDIR none)
FetchContent_Declare(cpython_wasi
  URL ${python_wasi}/python-${python_version}-wasi_sdk-24.zip
  URL_HASH SHA256=2e064d3fb8172471d39d741348efa722349c40b96301f69968dff714999c584b
  INACTIVITY_TIMEOUT 60
  SOURCE_SUBDIR none)
FetchContent_MakeAvailable(wasmtime_cli cpython cpython_wasi_build cpython_wasi)
set(python_build ${cpython_wasi_build_SOURCE_DIR})
file(GLOB python_hacl ${python_build}/Modules/_hacl/*.a)
set(python_libraries ${python_build}/libpython3.14.a ${python_build}/Modules/_decimal/libmpdec/libmpdec.a
  ${python_hacl} ${python_build}/Modules/expat/libexpat.a)
set(python_sources ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/python/runtime.c)
set(python_raw_wasm ${CMAKE_CURRENT_BINARY_DIR}/python-uninitialized.wasm)
set(python_wasm ${CMAKE_CURRENT_BINARY_DIR}/python.wasm)
add_custom_command(OUTPUT ${python_raw_wasm}
  COMMAND ${wasi_sdk_SOURCE_DIR}/bin/clang --target=wasm32-wasip1 -std=c23 -O2 -s
    -mexec-model=reactor -D_WASI_EMULATED_SIGNAL -D_WASI_EMULATED_GETPID
    -D_WASI_EMULATED_PROCESS_CLOCKS -I${cpython_SOURCE_DIR}/Include -I${python_build}
    -Wl,-z,stack-size=8388608 -Wl,--stack-first
    -o ${python_raw_wasm} ${python_sources} ${python_libraries} -ldl -lm
    -lwasi-emulated-signal -lwasi-emulated-getpid -lwasi-emulated-process-clocks
  DEPENDS ${python_sources} ${python_libraries} ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/boundary.h
    ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/python/prelude.py
  COMMENT "Compiling the Python runtime")
add_custom_command(OUTPUT ${python_wasm}
  COMMAND ${wasmtime_cli_SOURCE_DIR}/wasmtime wizer -S cli=y -f modlock_initialize
    --dir ${cpython_wasi_SOURCE_DIR}/lib::/lib
    --preload modlock=${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/python/host.wat
    -o ${python_wasm} ${python_raw_wasm}
  DEPENDS ${python_raw_wasm} ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes/python/host.wat
  COMMENT "Initializing the Python runtime")
add_custom_target(python_runtime ALL DEPENDS ${python_wasm})
install(FILES ${python_wasm} DESTINATION ${CMAKE_INSTALL_BINDIR})
install(FILES ${cpython_SOURCE_DIR}/LICENSE DESTINATION ${CMAKE_INSTALL_BINDIR}
  RENAME python-LICENSE)

# modlock-sigcheck checks the recorded signatures against game binaries on
# disk; it runs on any host, so it carries its own copy of the decoder.
add_executable(modlock-sigcheck src/sigcheck/main.cc third_party/safetyhook/Zydis.c)
target_include_directories(modlock-sigcheck SYSTEM PRIVATE third_party/safetyhook)
target_link_libraries(modlock-sigcheck PRIVATE modlock::sdk)
install(TARGETS modlock-sigcheck RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})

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
  set(gtest_force_shared_crt ON CACHE BOOL "" FORCE)
  add_subdirectory(third_party/googletest EXCLUDE_FROM_ALL)
  include(GoogleTest)

  # The tests build into two executables, so a change to the SDK relinks two
  # binaries rather than one per test file. CTest still runs each case in its
  # own process, so no case sees another's process state, and a case keeps its
  # Suite.Name for --gtest_filter. Discovery runs when the tests do, so a
  # cross-compiled build still builds. Every test file keeps its helpers in an
  # anonymous namespace, since all of them now share one program.
  #
  # modlock_tests holds the cases that need only the SDK and the host sources
  # they test.
  add_executable(modlock_tests
    tests/gameinterop/abilities/ability_charge_limit_test.cc
    tests/gameinterop/abilities/ability_definitions_test.cc
    tests/gameinterop/abilities/item_quality_test.cc
    tests/gameinterop/abilities/ability_input_hook_test.cc
    tests/gameinterop/abilities/ability_modifier_test.cc
    tests/host/callbacks_test.cc
    tests/camera/camera_path_test.cc
    tests/gameinterop/combat/combat_events_test.cc
    tests/wasm/core/console_lines_test.cc
    tests/wasm/core/console_queue_test.cc
    tests/gameinterop/server/console_variables_test.cc
    tests/gameinterop/server/engine_server_test.cc
    tests/wasm/core/entity_rules_test.cc
    tests/host/frame_clock_test.cc
    tests/gameinterop/modules/game_symbols_test.cc
    tests/gameinterop/abilities/ability_owner_guard_test.cc
    tests/gameinterop/players/connection_tracker_test.cc
    tests/gameinterop/server/frame_hook_test.cc
    tests/gameinterop/server/frame_timing_test.cc
    tests/gameinterop/players/hero_definitions_test.cc
    tests/gameinterop/players/hero_initialization_test.cc
    tests/gameinterop/entities/keyvalues_test.cc
    tests/gameinterop/combat/projectile_contact_test.cc
    tests/gameinterop/entities/resource_service_test.cc
    tests/gameinterop/entities/schema_abi_test.cc
    tests/gameinterop/modules/signature_test.cc
    tests/gameinterop/server/team_fields_test.cc
    tests/gameinterop/entities/teleport_test.cc
    tests/gameinterop/modules/thunk_owner_test.cc
    tests/gameinterop/server/transmit_hook_test.cc
    tests/gameinterop/modules/virtual_slots_test.cc
    tests/gameinterop/modules/vtable_slot_hook_test.cc
    tests/gameinterop/entities/world_entities_test.cc
    tests/gameinterop/modules/mapped_module_image_test.cc
    tests/gameinterop/abilities/modifier_slots_test.cc
    tests/gameinterop/abilities/modifier_states_test.cc
    tests/gameinterop/input/button_edges_test.cc
    tests/gameinterop/input/client_command_hook_test.cc
    tests/gameinterop/server/client_convar_queries_test.cc
    tests/gameinterop/code_bytes_test.cc
    tests/gameinterop/code_site_test.cc
    tests/gameinterop/list_entry_test.cc
    tests/gameinterop/messages/native_chat_hook_test.cc
    tests/gameinterop/messages/native_effect_filter_test.cc
    tests/gameinterop/combat/own_shot_guard_test.cc
    tests/gameinterop/result_list_test.cc
    tests/gameinterop/combat/hero_pair_test.cc
    tests/gameinterop/messages/native_ping_filter_test.cc
    tests/gameinterop/messages/native_user_messages_test.cc
    tests/net/listen_boot_test.cc
    tests/gameinterop/pawn/pawn_observer_ability_test.cc
    tests/gameinterop/pawn/pawn_observer_hero_change_test.cc
    tests/gameinterop/pawn/pawn_observer_items_test.cc
    tests/gameinterop/pawn/pawn_observer_stamina_test.cc
    tests/gameinterop/pawn/pawn_observer_selection_test.cc
    tests/gameinterop/pawn/pawn_observer_test.cc
    tests/host/plugin_host_test.cc
    tests/gameinterop/server/precache_list_test.cc
    tests/gameinterop/pawn/preparation_movement_test.cc
    tests/quake/movement_test.cc
    tests/gameinterop/entities/schema_enum_test.cc
    tests/gameinterop/pawn/setpawn_observe_test.cc
    tests/host_app/stdio_guard_test.cc
    tests/wasm/movement/step_table_test.cc
    tests/wasm/seating/team_seating_test.cc
    tests/wasm/combat/combat_queue_test.cc
    tests/wasm/definitions/definition_changes_test.cc
    tests/wasm/definitions/definition_text_fields_test.cc
    tests/wasm/fields/field_storage_test.cc
    tests/wasm/core/files_test.cc
    tests/wasm/plugin/frame_pacer_test.cc
    tests/wasm/plugin/handoff_state_test.cc
    tests/wasm/heroes/hero_picks_test.cc
    tests/wasm/restores/hero_restore_test.cc
    tests/wasm/ui/locales_test.cc
    tests/wasm/metrics/metrics_test.cc
    tests/wasm/runtime/module_cache_test.cc
    tests/wasm/restores/npc_restore_test.cc
    tests/wasm/plugin/restart_offer_test.cc
    tests/wasm/settings/settings_test.cc
    tests/wasm/ui/ui_test.cc
    tests/wasm/ui/ui_documents_test.cc
    tests/wasm/ui/ui_layouts_test.cc
    tests/wasm/ui/ui_lists_test.cc
    tests/render/world_effect_game_factory_test.cc
    tests/render/world_text_game_factory_test.cc
    src/wasm/combat/combat_queue.cc
    src/wasm/core/console_lines.cc
    src/wasm/core/console_queue.cc
    src/wasm/definitions/definition_changes.cc
    src/wasm/definitions/definition_entries.cc
    src/wasm/definitions/definition_paths.cc
    src/wasm/core/entity_rules.cc
    src/wasm/fields/field_storage.cc
    src/wasm/core/files.cc
    src/wasm/ui/locales.cc
    src/wasm/plugin/handoff_state.cc
    src/wasm/restores/hero_restore.cc
    src/wasm/metrics/metrics.cc
    src/wasm/runtime/module_cache.cc
    src/wasm/restores/npc_restore.cc
    src/wasm/plugin/restart_offer.cc
    src/wasm/settings/settings.cc
    src/wasm/ui/client_text.cc
    src/wasm/ui/ui.cc
    src/wasm/ui/ui_check.cc
    src/wasm/ui/ui_documents.cc
    src/wasm/ui/ui_locales.cc
    src/wasm/ui/ui_reports.cc
    src/wasm/world/visibility.cc
    ${modlock_quake_sources})
  target_include_directories(modlock_tests PRIVATE src)
  target_compile_definitions(modlock_tests PRIVATE
    MODLOCK_GAME_SIGNATURES_FILE="${CMAKE_CURRENT_SOURCE_DIR}/data/game_signatures.txtpb")
  target_link_libraries(modlock_tests PRIVATE modlock::sdk wasmtime::wasmtime gtest_main)
  gtest_discover_tests(modlock_tests DISCOVERY_MODE PRE_TEST DISCOVERY_TIMEOUT 60)

  # modlock_mod_tests holds the cases that run built mods: the Go example and
  # the Luau and Python examples on their runtimes, and a Go mod that serves
  # and calls extension services, against the host and its fixtures.
  # language_mods_test runs the Go example mod, so it builds it with Go, and
  # the Luau example on the Luau runtime.
  set(hello_go_wasm ${CMAKE_CURRENT_BINARY_DIR}/hello-go.wasm)
  file(GLOB_RECURSE hello_go_sources CONFIGURE_DEPENDS mod/*.go examples/hello-go/*.go src/*.pb.go)
  add_custom_command(OUTPUT ${hello_go_wasm}
    COMMAND ${CMAKE_COMMAND} -E env GOOS=wasip1 GOARCH=wasm
      ${MODLOCK_GO} build -buildmode=c-shared -o ${hello_go_wasm} ./examples/hello-go
    WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR}
    DEPENDS ${hello_go_sources} go.mod)
  add_custom_target(hello_go_wasm DEPENDS ${hello_go_wasm})
  # wasm_host_test runs a Go mod that serves and calls extension services.
  set(extension_go_wasm ${CMAKE_CURRENT_BINARY_DIR}/extension-go.wasm)
  file(GLOB_RECURSE extension_go_sources CONFIGURE_DEPENDS mod/*.go tests/wasm/extension-go/*.go
    src/*.pb.go)
  add_custom_command(OUTPUT ${extension_go_wasm}
    COMMAND ${CMAKE_COMMAND} -E env GOOS=wasip1 GOARCH=wasm
      ${MODLOCK_GO} build -buildmode=c-shared -o ${extension_go_wasm} ./tests/wasm/extension-go
    WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR}
    DEPENDS ${extension_go_sources} go.mod)
  add_custom_target(extension_go_wasm DEPENDS ${extension_go_wasm})
  add_executable(modlock_mod_tests
    tests/host_app/gameless_host_test.cc
    tests/host_app/host_fixtures_test.cc
    tests/step/step_module_test.cc
    tests/wasm/controllers/controller_table_test.cc
    tests/wasm/core/lifetime_test.cc
    tests/wasm/core/module_state_test.cc
    tests/wasm/players/attendance_test.cc
    tests/wasm/players/player_scope_test.cc
    tests/wasm/plugin/wasm_host_test.cc
    tests/wasm/runtime/instance_test.cc
    tests/wasm/runtime/language_mods_test.cc
    tests/wasm/runtime/stack_samples_test.cc
    tests/wasm/core/mod_log_test.cc
    src/host_app/control/control.pb.cc
    src/host_app/control_link.cc
    src/host_app/fixtures.cc
    src/host_app/packet_socket.cc
    src/host_app/score_connections.cc
    src/wasm/players/attendance.cc
    src/wasm/controllers/controller_table.cc
    src/wasm/runtime/instance.cc
    src/wasm/core/mod_log.cc
    src/wasm/runtime/module_cache.cc
    src/wasm/players/player_scope.cc
    src/wasm/runtime/runtime.cc
    src/wasm/runtime/stack_samples.cc)
  # These tests run the host's own World and WasmPlugin, which the Windows
  # library does not export.
  if(NOT WIN32)
    target_sources(modlock_mod_tests PRIVATE
      tests/wasm/plugin/content_addon_test.cc
      tests/wasm/world/world_mods_test.cc
      tests/wasm/world/world_test.cc)
  endif()
  add_dependencies(modlock_mod_tests hello_go_wasm extension_go_wasm luau_runtime python_runtime
    quickjs_runtime)
  target_include_directories(modlock_mod_tests PRIVATE src)
  target_compile_definitions(modlock_mod_tests PRIVATE HELLO_GO_WASM="${hello_go_wasm}"
    EXTENSION_GO_WASM="${extension_go_wasm}" LUAU_WASM="${luau_wasm}"
    QUICKJS_WASM="${quickjs_wasm}"
    ENTITIES_PREVIOUS_JS="${CMAKE_CURRENT_SOURCE_DIR}/tests/wasm/entities-previous/build/mod.js"
    ENTITIES_MOD="${CMAKE_CURRENT_SOURCE_DIR}/tests/wasm/entities"
    MODLOCK_WASM_SOURCES="${CMAKE_CURRENT_SOURCE_DIR}/src/wasm"
    HELLO_LUAU_MAIN="${CMAKE_CURRENT_SOURCE_DIR}/examples/hello-luau/main.luau"
    LUAU_LIBRARY="${CMAKE_CURRENT_SOURCE_DIR}/luau/modlock" PYTHON_WASM="${python_wasm}"
    HELLO_PYTHON_MAIN="${CMAKE_CURRENT_SOURCE_DIR}/examples/hello-python/main.py"
    PYTHON_LIBRARY="${CMAKE_CURRENT_SOURCE_DIR}/python/modlock")
  target_link_libraries(modlock_mod_tests PRIVATE modlock::sdk wasmtime::wasmtime gtest_main)
  if(WIN32)
    target_link_libraries(modlock_mod_tests PRIVATE ws2_32)
  endif()
  gtest_discover_tests(modlock_mod_tests DISCOVERY_MODE PRE_TEST DISCOVERY_TIMEOUT 60)

  add_executable(modlock_rl_actor_test
    tests/wasm/rl/rl_actor_service_test.cc)
  add_dependencies(modlock_rl_actor_test quickjs_runtime)
  target_include_directories(modlock_rl_actor_test PRIVATE src)
  target_compile_definitions(modlock_rl_actor_test PRIVATE
    QUICKJS_WASM_DIR="${CMAKE_CURRENT_BINARY_DIR}"
    RL_ACTOR_TESTDATA_DIR="${CMAKE_CURRENT_SOURCE_DIR}/tests/wasm/rl/testdata")
  target_link_libraries(modlock_rl_actor_test PRIVATE modlock::sdk wasmtime::wasmtime gtest_main)
  gtest_discover_tests(modlock_rl_actor_test DISCOVERY_MODE PRE_TEST DISCOVERY_TIMEOUT 60)
endif()
