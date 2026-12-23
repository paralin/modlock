#!/bin/sh
# Builds the lighting shaders to SPIR-V beside their sources. It needs glslc,
# from the Vulkan SDK or the shaderc package.
set -e
cd "$(dirname "$0")/../internal/lightbake/shaders"
for source in *.comp; do
  glslc --target-env=vulkan1.2 -O "$source" -o "${source%.comp}.spv"
done
