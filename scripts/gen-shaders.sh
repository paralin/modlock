#!/bin/sh
# Builds the lighting shaders to SPIR-V beside their sources. It needs glslc,
# from the Vulkan SDK or the shaderc package.
set -e
cd "$(dirname "$0")/../cmd/modlock-lightbake/internal/lightbake/shaders"
for source in *.comp; do
  name="${source%.comp}"
  glslc --target-env=vulkan1.2 -O "$source" -o "$name.spv"
  if [ "$name" != "settle" ]; then
    glslc --target-env=vulkan1.2 -O -DUSE_BVH "$source" -o "${name}_bvh.spv"
  fi
done
