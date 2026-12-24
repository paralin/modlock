package kv3

import (
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// DecodeResource returns the KeyValues3 of a compiled resource's block tagged
// tag, or of bare binary KeyValues3. With an empty tag it takes the first
// block that holds KeyValues3, ahead of RED2, the compiler's record of its
// inputs.
func DecodeResource(data []byte, tag string) (any, error) {
	// Bare KeyValues3 has no blocks.
	if value, err := Decode(data); err == nil || errors.Is(err, ErrLimit) {
		return value, err
	}
	blocks, err := resource.Read(data)
	if err != nil {
		return nil, err
	}

	// Read the block asked for.
	if tag != "" {
		block, ok := resource.Find(blocks, tag)
		if !ok {
			return nil, errors.Errorf("the resource has no %s block", tag)
		}
		return Decode(block)
	}

	// Or find the first that reads.
	for _, block := range blocks {
		if block.Tag == "RED2" {
			continue
		}
		if value, err := Decode(block.Data); err == nil || errors.Is(err, ErrLimit) {
			return value, err
		}
	}
	if block, ok := resource.Find(blocks, "RED2"); ok {
		return Decode(block)
	}
	return nil, errors.New("no block of the resource holds KeyValues3")
}
