package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
)

// writeJSON writes v to the file called path, or to stdout when path is empty.
// The file is only touched once all of v could be encoded.
func writeJSON(path string, stdout io.Writer, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	if path == "" {
		_, err := stdout.Write(b.Bytes())
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}
