# The tests build into two executables, so a change to the SDK relinks two
# binaries rather than one per test file. CTest still runs each case in its
# own process, so no case sees another's process state, and a case keeps its
# Suite.Name for --gtest_filter. Discovery runs when the tests do, so a
# cross-compiled build still builds. Every test file keeps its helpers in an
# anonymous namespace, since all of them share one program.
set(gtest_force_shared_crt ON CACHE BOOL "" FORCE)
add_subdirectory(third_party/googletest EXCLUDE_FROM_ALL)
include(GoogleTest)

# modlock_add_tests builds the test executable name from its sources.
function(modlock_add_tests name)
  add_executable(${name} ${ARGN})
  target_include_directories(${name} PRIVATE src)
  target_link_libraries(${name} PRIVATE modlock::sdk wasmtime::wasmtime gtest_main)
  gtest_discover_tests(${name} DISCOVERY_MODE PRE_TEST DISCOVERY_TIMEOUT 60)
endfunction()

# The cases that run built mods on their language runtimes, or a compiled step
# module, against the host.
set(mod_tests gameless_host host_fixtures step_module wasm_host wasm_instance wasm_mod_log)
list(TRANSFORM mod_tests REPLACE "(.+)" "${CMAKE_CURRENT_SOURCE_DIR}/tests/\\1_test.cc")

# modlock_tests holds the other cases, which need only the SDK. It compiles the
# internal sources it tests, which the SDK does not export on Windows.
file(GLOB sdk_tests CONFIGURE_DEPENDS tests/*_test.cc)
list(REMOVE_ITEM sdk_tests ${mod_tests})
set(sdk_test_sources ${modlock_quake_sources})
foreach(source IN ITEMS combat/definition_changes core/console_lines core/files core/locales
    core/metrics core/settings players/hero_restore players/player_scope runtime/module_cache ui/ui
    world/bots world/field_storage world/npc_restore world/placed)
  list(APPEND sdk_test_sources src/wasm/${source}.cc)
endforeach()
modlock_add_tests(modlock_tests ${sdk_tests} ${sdk_test_sources})
target_compile_definitions(modlock_tests PRIVATE
  MODLOCK_GAME_SIGNATURES_FILE="${CMAKE_CURRENT_SOURCE_DIR}/data/game_signatures.txtpb"
  MODLOCK_WASM_SOURCES="${CMAKE_CURRENT_SOURCE_DIR}/src/wasm")

# The mod tests need the language runtimes and the example mods.
if(NOT TARGET luau_runtime OR NOT EXISTS ${CMAKE_CURRENT_SOURCE_DIR}/examples/hello-go)
  return()
endif()

# modlock_add_go_mod compiles a Go package to name.wasm beside the tests.
function(modlock_add_go_mod name package)
  file(GLOB_RECURSE sources CONFIGURE_DEPENDS mod/*.go ${package}/*.go src/*.pb.go)
  set(module ${CMAKE_CURRENT_BINARY_DIR}/${name}.wasm)
  add_custom_command(OUTPUT ${module}
    COMMAND ${CMAKE_COMMAND} -E env GOOS=wasip1 GOARCH=wasm
      ${MODLOCK_GO} build -buildmode=c-shared -o ${module} ./${package}
    WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR}
    DEPENDS ${sources} go.mod)
  add_custom_target(${name}_wasm DEPENDS ${module})
endfunction()
modlock_add_go_mod(hello-go examples/hello-go)
modlock_add_go_mod(extension-go tests/wasm/extension-go)

set(mod_test_sources)
foreach(source IN ITEMS control/control.pb control_link fixtures score_connections)
  list(APPEND mod_test_sources src/host_app/${source}.cc)
endforeach()
foreach(source IN ITEMS players/attendance players/controller_table players/player_scope
    runtime/instance runtime/mod_log runtime/module_cache runtime/runtime runtime/stack_samples)
  list(APPEND mod_test_sources src/wasm/${source}.cc)
endforeach()
modlock_add_tests(modlock_mod_tests ${mod_tests} ${mod_test_sources})
if(NOT WIN32)
  target_sources(modlock_mod_tests PRIVATE
    tests/wasm/combat_queue_test.cc
    tests/wasm/handoff_state_test.cc
    tests/wasm/restart_offer_test.cc
    tests/wasm/world/world_mods_test.cc
    tests/wasm/world/world_test.cc)
endif()
add_dependencies(modlock_mod_tests hello-go_wasm extension-go_wasm luau_runtime python_runtime
  quickjs_runtime)
target_compile_definitions(modlock_mod_tests PRIVATE
  HELLO_GO_WASM="${CMAKE_CURRENT_BINARY_DIR}/hello-go.wasm"
  EXTENSION_GO_WASM="${CMAKE_CURRENT_BINARY_DIR}/extension-go.wasm"
  LUAU_WASM="${luau_wasm}" QUICKJS_WASM="${quickjs_wasm}" PYTHON_WASM="${python_wasm}"
  ENTITIES_PREVIOUS_JS="${CMAKE_CURRENT_SOURCE_DIR}/tests/wasm/entities-previous/build/mod.js"
  ENTITIES_MOD="${CMAKE_CURRENT_SOURCE_DIR}/tests/wasm/entities"
  HELLO_LUAU_MAIN="${CMAKE_CURRENT_SOURCE_DIR}/examples/hello-luau/main.luau"
  LUAU_LIBRARY="${CMAKE_CURRENT_SOURCE_DIR}/luau/modlock"
  HELLO_PYTHON_MAIN="${CMAKE_CURRENT_SOURCE_DIR}/examples/hello-python/main.py"
  PYTHON_LIBRARY="${CMAKE_CURRENT_SOURCE_DIR}/python/modlock")
if(WIN32)
  target_link_libraries(modlock_mod_tests PRIVATE ws2_32)
endif()
