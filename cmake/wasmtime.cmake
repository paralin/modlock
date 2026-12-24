# Wasmtime runs WebAssembly mods. Its prebuilt C API release is downloaded for
# the target platform, or taken from MODLOCK_WASMTIME_DIR when set, and
# provided as the imported shared library wasmtime::wasmtime.
include(FetchContent)

set(MODLOCK_WASMTIME_VERSION 50.0.5)
set(MODLOCK_WASMTIME_DIR "" CACHE PATH "Extracted Wasmtime C API release to use instead of downloading one")

# The Windows import library is named for its toolchain; the other platforms
# link the shared library itself.
set(wasmtime_implib)
if(MINGW)
  set(wasmtime_target x86_64-mingw-c-api.zip)
  set(wasmtime_sha256 c480a2b3ed143e67b9b458096056e38fb3d08b86cef0a46f08dcd75ebe5ec968)
  set(wasmtime_library wasmtime.dll)
  set(wasmtime_implib libwasmtime.dll.a)
elseif(WIN32)
  set(wasmtime_target x86_64-windows-c-api.zip)
  set(wasmtime_sha256 910fbabc4cf4184f528e8621845af5cf6a9529586fa3f517568710f611e6e057)
  set(wasmtime_library wasmtime.dll)
  set(wasmtime_implib wasmtime.dll.lib)
elseif(APPLE)
  set(wasmtime_library libwasmtime.dylib)
  if(CMAKE_SYSTEM_PROCESSOR MATCHES "arm64|aarch64")
    set(wasmtime_target aarch64-macos-c-api.tar.xz)
    set(wasmtime_sha256 2fe6117bf6eacfc2224fb920a888cadc3a0585e321de83b2e33851d091ba8615)
  else()
    set(wasmtime_target x86_64-macos-c-api.tar.xz)
    set(wasmtime_sha256 5f6d023b82898934e24cf8aee4cee93a00dfb7938068db8b091a36788a381050)
  endif()
else()
  set(wasmtime_library libwasmtime.so)
  if(CMAKE_SYSTEM_PROCESSOR MATCHES "aarch64|arm64")
    set(wasmtime_target aarch64-linux-c-api.tar.xz)
    set(wasmtime_sha256 02e42a1bcf143f6a84d8b3492e9e77937b5c8c19a2fca49bffd500631f32a6ec)
  else()
    set(wasmtime_target x86_64-linux-c-api.tar.xz)
    set(wasmtime_sha256 fcafb52329d5b1bb738fc237a1e18c8b4a7aefd8f3c52f5eb203716a89c0e1ef)
  endif()
endif()

# An INACTIVITY_TIMEOUT makes a transfer that stops sending bytes fail with a
# code the download step retries, where it would otherwise wait forever.
if(MODLOCK_WASMTIME_DIR)
  set(wasmtime_dir ${MODLOCK_WASMTIME_DIR})
else()
  FetchContent_Declare(wasmtime
    URL https://github.com/bytecodealliance/wasmtime/releases/download/v${MODLOCK_WASMTIME_VERSION}/wasmtime-v${MODLOCK_WASMTIME_VERSION}-${wasmtime_target}
    URL_HASH SHA256=${wasmtime_sha256}
    INACTIVITY_TIMEOUT 60
    DOWNLOAD_EXTRACT_TIMESTAMP ON)
  FetchContent_MakeAvailable(wasmtime)
  set(wasmtime_dir ${wasmtime_SOURCE_DIR})
endif()

set(MODLOCK_WASMTIME_LIBRARY ${wasmtime_dir}/lib/${wasmtime_library})
add_library(wasmtime::wasmtime SHARED IMPORTED GLOBAL)
set_target_properties(wasmtime::wasmtime PROPERTIES
  INTERFACE_INCLUDE_DIRECTORIES ${wasmtime_dir}/include
  IMPORTED_LOCATION ${MODLOCK_WASMTIME_LIBRARY})
if(wasmtime_implib)
  set_target_properties(wasmtime::wasmtime PROPERTIES
    IMPORTED_IMPLIB ${wasmtime_dir}/lib/${wasmtime_implib})
elseif(NOT APPLE)
  set_target_properties(wasmtime::wasmtime PROPERTIES IMPORTED_NO_SONAME TRUE)
endif()
