package usersettings

import (
	"encoding/json"
	"os"
)

// ReadJSON decodes a file into dst, preserving its defaults for absent fields.
func ReadJSON[T any](path string, dst *T) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

// MarshalJSON encodes a value with the given indentation and a trailing newline.
func MarshalJSON[T any](value T, indent string) ([]byte, error) {
	var data []byte
	var err error
	if indent == "" {
		data, err = json.Marshal(value)
	} else {
		data, err = json.MarshalIndent(value, "", indent)
	}
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// WriteJSON atomically replaces a file with formatted JSON.
func WriteJSON[T any](path string, value T, indent string) error {
	data, err := MarshalJSON(value, indent)
	if err != nil {
		return err
	}
	return WriteFile(path, data)
}
