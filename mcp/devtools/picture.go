package devtools

import (
	"os"
	"path/filepath"

	"github.com/paralin/modlock/mcp"
)

// Picture is one picture a render drew, or could not.
type Picture struct {
	// File is the picture's file.
	File string `json:"file"`
	// Subject is what it shows.
	Subject string `json:"subject"`
	// Missing are the parts the picture lacks, with why.
	Missing []string `json:"missing,omitempty"`
	// Error says why there is no picture, or is empty.
	Error string `json:"error,omitempty"`
}

// attach describes pictures and attaches the file of each one drawn to the
// result.
func attach(pictures []Picture) (*mcp.Result, error) {
	// Describe each by its name alone, since its file will not last.
	files := make([]string, len(pictures))
	for i := range pictures {
		files[i], pictures[i].File = pictures[i].File, filepath.Base(pictures[i].File)
	}
	result, err := mcp.JSON(pictures)
	if err != nil {
		return nil, err
	}

	// Attach those that were drawn.
	for i, picture := range pictures {
		if picture.Error != "" {
			continue
		}
		data, err := os.ReadFile(files[i])
		if err != nil {
			return nil, err
		}
		result.AddImage("image/png", data)
	}
	return result, nil
}
