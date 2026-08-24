package audit

import (
	"encoding/json"
	"fmt"
)

func Details(values map[string]any) (string, error) {
	if values == nil {
		return "{}", nil
	}
	delete(values, "password")
	delete(values, "token")
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("encode audit details: %w", err)
	}
	return string(encoded), nil
}
