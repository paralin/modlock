# The language runtimes that TypeScript, Luau and Python mods run on, compiled
# for WASI. modlock-host loads each from beside the executable, where the build
# and the install both put it.
include(FetchContent)

# Name the build machine as wasi-sdk's releases do.
cmake_host_system_information(RESULT host_os QUERY OS_NAME)
string(TOLOWER "${CMAKE_HOST_SYSTEM_PROCESSOR}" host_arch)
if(host_arch MATCHES "^(arm64|aarch64)$")
  set(host_arch arm64)
else()
  set(host_arch x86_64)
endif()
if(host_os STREQUAL "macOS")
  set(host_platform ${host_arch}-macos)
elseif(host_os STREQUAL "Windows")
  set(host_platform ${host_arch}-windows)
else()
  set(host_platform ${host_arch}-linux)
endif()

# modlock_fetch declares the archive at url. An INACTIVITY_TIMEOUT makes a
# transfer that stops sending bytes fail with a code the download step retries,
# where it would otherwise wait forever.
function(modlock_fetch name url sha256)
  FetchContent_Declare(${name} URL ${url} URL_HASH SHA256=${sha256}
    INACTIVITY_TIMEOUT 60 SOURCE_SUBDIR none)
endfunction()

# wasi-sdk compiles every runtime: Luau raises its errors as C++ exceptions,
# which need the WebAssembly exception handling proposal and its unwinder.
set(wasi_sdk_sha256_arm64-linux f7e243dff54d60bcc576e94d6166b69f410f2500ae4a9ceef34315be10e77971)
set(wasi_sdk_sha256_arm64-macos 9c59398106b417f8f14913380fdf0097a8cc0ff4af9eb3ce0065a859e88d49e9)
set(wasi_sdk_sha256_arm64-windows 45e1c71f3e965621e7b98ebe1d37b0e4b1f77f3e8072113ffb4534e67b1a4b7c)
set(wasi_sdk_sha256_x86_64-linux b761e3a0721dbae9c09a0059e5fdb2bf917d1b4a8a7b430fb3b5aafb0984b2c4)
set(wasi_sdk_sha256_x86_64-macos 87d27fa8adc68dee59bfbf2e22a6d34ef717c34d6bf1d8af2a56fc929d9ce0eb)
set(wasi_sdk_sha256_x86_64-windows cccb5c323a9b34f0349a9b09e8804a0a7632c68c3310f4b5f437ed57d7e71d8f)
modlock_fetch(wasi_sdk
  https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-34/wasi-sdk-34.0-${host_platform}.tar.gz
  ${wasi_sdk_sha256_${host_platform}})
modlock_fetch(luau https://github.com/luau-lang/luau/archive/refs/tags/0.741.tar.gz
  deee653d0f5971b809ef67f50dbe8109ad369d7575e344cfe2013774fed2f4c6)
modlock_fetch(quickjs_ng https://github.com/quickjs-ng/quickjs/archive/refs/tags/v0.17.0.tar.gz
  559bc4c420475e55c7ab4510adbc562f55d7524d75e8e89d79ce4bb02f5687d9)
FetchContent_MakeAvailable(wasi_sdk luau quickjs_ng)
set(wasi_clang ${wasi_sdk_SOURCE_DIR}/bin/clang --target=wasm32-wasip1 -O2 -s -mexec-model=reactor)
set(wasi_clangxx ${wasi_sdk_SOURCE_DIR}/bin/clang++ --target=wasm32-wasip1 -O2 -s -mexec-model=reactor)
set(runtimes_dir ${CMAKE_CURRENT_SOURCE_DIR}/internal/runtimes)

# modlock_install_runtime builds language's module by default and installs it
# with its license.
function(modlock_install_runtime language module license)
  add_custom_target(${language}_runtime ALL DEPENDS ${module})
  install(FILES ${module} DESTINATION ${CMAKE_INSTALL_BINDIR})
  install(FILES ${license} DESTINATION ${CMAKE_INSTALL_BINDIR} RENAME ${language}-LICENSE)
endfunction()

# Luau mods run on Luau.
set(luau_sources ${runtimes_dir}/luau/runtime.cc)
set(luau_includes)
foreach(part IN ITEMS Common Ast Bytecode Compiler VM)
  file(GLOB part_sources ${luau_SOURCE_DIR}/${part}/src/*.cpp)
  list(APPEND luau_sources ${part_sources})
  list(APPEND luau_includes -I${luau_SOURCE_DIR}/${part}/include)
endforeach()
set(luau_wasm ${CMAKE_CURRENT_BINARY_DIR}/luau.wasm)
add_custom_command(OUTPUT ${luau_wasm}
  COMMAND ${wasi_clangxx} -std=c++20 -fwasm-exceptions -mllvm -wasm-use-legacy-eh=false
    -D_WASI_EMULATED_PROCESS_CLOCKS -Wno-c23-extensions ${luau_includes}
    -Wl,-z,stack-size=2097152
    -o ${luau_wasm} ${luau_sources} -lunwind -lwasi-emulated-process-clocks
  DEPENDS ${luau_sources} ${runtimes_dir}/boundary.h ${runtimes_dir}/luau/prelude.luau
  COMMENT "Compiling the Luau runtime")
modlock_install_runtime(luau ${luau_wasm} ${luau_SOURCE_DIR}/LICENSE.txt)

# TypeScript and JavaScript mods run on QuickJS.
set(quickjs_sources ${runtimes_dir}/quickjs/runtime.c)
foreach(part IN ITEMS dtoa libregexp libunicode quickjs)
  list(APPEND quickjs_sources ${quickjs_ng_SOURCE_DIR}/${part}.c)
endforeach()
set(quickjs_wasm ${CMAKE_CURRENT_BINARY_DIR}/quickjs.wasm)
add_custom_command(OUTPUT ${quickjs_wasm}
  COMMAND ${wasi_clang} -D_GNU_SOURCE -I${quickjs_ng_SOURCE_DIR} -Wl,-z,stack-size=2097152
    -o ${quickjs_wasm} ${quickjs_sources}
  DEPENDS ${quickjs_sources} ${runtimes_dir}/boundary.h
  COMMENT "Compiling the QuickJS runtime")
modlock_install_runtime(quickjs ${quickjs_wasm} ${quickjs_ng_SOURCE_DIR}/LICENSE)

# Python mods run on CPython for WASI, linked from its published WASI build
# and snapshotted by Wizer after the interpreter starts, so an instance begins
# with Python initialized and reads no files.
set(wasmtime_cli_sha256_arm64-linux ad5dae562d7463387d55d68222604c8e3f36f8aa3496d8f9d032dabd46059c57)
set(wasmtime_cli_sha256_arm64-macos 5f277605d254c4592847412eb0d48ddc33e9b098508d9308c745d962874ccb5c)
set(wasmtime_cli_sha256_arm64-windows 8762c2f2450e4b21034130f158b2ad0a569d57451173f2b732b56257df202e64)
set(wasmtime_cli_sha256_x86_64-linux 867b5220e10a53ede88101008873b8c3904cd17e09190b564e97bd83e1550d8d)
set(wasmtime_cli_sha256_x86_64-macos d6d008feeef8ceb2fd879fd34aef328411d41f69b328fc586c407e8545dcebfc)
set(wasmtime_cli_sha256_x86_64-windows 8b576915ba7ad4dda44ecb9dbba85de86a1c5c2f30f879d5d3324eb8949469e4)
if(host_os STREQUAL "Windows")
  set(wasmtime_cli_archive zip)
else()
  set(wasmtime_cli_archive tar.xz)
endif()
string(REPLACE arm64 aarch64 wasmtime_cli_platform ${host_platform})
modlock_fetch(wasmtime_cli
  https://github.com/bytecodealliance/wasmtime/releases/download/v${MODLOCK_WASMTIME_VERSION}/wasmtime-v${MODLOCK_WASMTIME_VERSION}-${wasmtime_cli_platform}.${wasmtime_cli_archive}
  ${wasmtime_cli_sha256_${host_platform}})
set(python_version 3.14.7)
set(python_wasi https://github.com/brettcannon/cpython-wasi-build/releases/download/v${python_version})
modlock_fetch(cpython https://www.python.org/ftp/python/${python_version}/Python-${python_version}.tgz
  62859805f6fdf25e2bcbf3fa3217801e1996887ca33e6a2af80674bdfa2dbe07)
modlock_fetch(cpython_wasi_build ${python_wasi}/_build-python-${python_version}-wasi_sdk-24.zip
  a2a9fca77dc47bb9d2b0dd7d04538f8aa188e5f0a87b362fd569c0d024039100)
modlock_fetch(cpython_wasi ${python_wasi}/python-${python_version}-wasi_sdk-24.zip
  2e064d3fb8172471d39d741348efa722349c40b96301f69968dff714999c584b)
FetchContent_MakeAvailable(wasmtime_cli cpython cpython_wasi_build cpython_wasi)
set(python_build ${cpython_wasi_build_SOURCE_DIR})
file(GLOB python_hacl ${python_build}/Modules/_hacl/*.a)
set(python_libraries ${python_build}/libpython3.14.a
  ${python_build}/Modules/_decimal/libmpdec/libmpdec.a ${python_hacl}
  ${python_build}/Modules/expat/libexpat.a)
set(python_source ${runtimes_dir}/python/runtime.c)
set(python_raw_wasm ${CMAKE_CURRENT_BINARY_DIR}/python-uninitialized.wasm)
set(python_wasm ${CMAKE_CURRENT_BINARY_DIR}/python.wasm)
add_custom_command(OUTPUT ${python_raw_wasm}
  COMMAND ${wasi_clang} -std=c23 -D_WASI_EMULATED_SIGNAL -D_WASI_EMULATED_GETPID
    -D_WASI_EMULATED_PROCESS_CLOCKS -I${cpython_SOURCE_DIR}/Include -I${python_build}
    -Wl,-z,stack-size=8388608 -Wl,--stack-first
    -o ${python_raw_wasm} ${python_source} ${python_libraries} -ldl -lm
    -lwasi-emulated-signal -lwasi-emulated-getpid -lwasi-emulated-process-clocks
  DEPENDS ${python_source} ${python_libraries} ${runtimes_dir}/boundary.h
    ${runtimes_dir}/python/prelude.py
  COMMENT "Compiling the Python runtime")
add_custom_command(OUTPUT ${python_wasm}
  COMMAND ${wasmtime_cli_SOURCE_DIR}/wasmtime wizer -S cli=y -f modlock_initialize
    --dir ${cpython_wasi_SOURCE_DIR}/lib::/lib
    --preload modlock=${runtimes_dir}/python/host.wat
    -o ${python_wasm} ${python_raw_wasm}
  DEPENDS ${python_raw_wasm} ${runtimes_dir}/python/host.wat
  COMMENT "Initializing the Python runtime")
modlock_install_runtime(python ${python_wasm} ${cpython_SOURCE_DIR}/LICENSE)
