//go:build deps_only

package sdk

// The generator's compiler reads descriptor.proto, which sdk.proto imports.
import _ "github.com/aperturerobotics/protobuf/src/google/protobuf"
