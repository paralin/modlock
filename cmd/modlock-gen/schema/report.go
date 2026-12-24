package schema

import "github.com/paralin/modlock/src/wasm/sdk"

// Report is one console command a player's client reports with.
type Report struct {
	*sdk.Report
	// Name is the report's name in the schema, such as game_action.
	Name string
	// Doc is its comment.
	Doc string
	// Message holds the command's words.
	Message *Message
}
