package auditlog

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/google/go-cmp/cmp"
)

type compMap map[string]any

// DiffRecord is one version in a model's history together with the fields that
// changed relative to the previous version. It is returned by
// Core.QueryDiffAllVersionByModelID.
type DiffRecord struct {
	ID            int
	ModelID       string
	ModelType     string
	Method        string
	Path          string
	Version       int
	UpdatedBy     *string
	UpdatedAt     *time.Time
	ChangedFields []Field
}

// Field is a single changed attribute between two versions. The values are the
// decoded JSON of the payloads: a number is a float64. One that a float64 would
// round, such as an integer above 2^53, keeps all its digits: it prints and
// marshals as the number it was.
type Field struct {
	Key      string
	OldValue any
	NewValue any
}

// normalizeMap decodes JSON into a map and strips the volatile audit fields
// (updated_at/updated_by) so two snapshots that differ only in those are equal.
func normalizeMap(jsonData []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(jsonData, &m, exactNumbers); err != nil {
		return nil, fmt.Errorf("failed to unmarshal JSON: %w", err)
	}
	removeKeys(m, "updated_at")
	removeKeys(m, "updated_by")
	return m, nil
}

// normalizeJSON is normalizeMap re-encoded to JSON.
func normalizeJSON(jsonData []byte) ([]byte, error) {
	m, err := normalizeMap(jsonData)
	if err != nil {
		return nil, err
	}
	normalizedJSON, err := json.Marshal(m, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal JSON: %w", err)
	}
	return normalizedJSON, nil
}

// payloadsEqual reports whether two JSON payloads are equal after normalization.
func payloadsEqual(a, b []byte) (bool, error) {
	na, err := normalizeMap(a)
	if err != nil {
		return false, err
	}
	nb, err := normalizeMap(b)
	if err != nil {
		return false, err
	}
	return cmp.Equal(na, nb, byValue), nil
}

// removeKeys recursively traverses the map and removes any specified keys.
func removeKeys(data any, keyToRemove string) {
	switch v := data.(type) {
	case map[string]any:
		// If it's a map, check for the key and remove it
		for key, value := range v {
			if key == keyToRemove {
				delete(v, key)
				continue
			}
			// If the value is a map or slice, deep dive into it
			removeKeys(value, keyToRemove)
		}
	case []any:
		// If it's an array, recursively process each element
		for _, item := range v {
			removeKeys(item, keyToRemove)
		}
	}
}

func diff(curVer, prevVer []byte) (string, error) {
	var err error

	var resultCur compMap
	err = json.Unmarshal(curVer, &resultCur, exactNumbers)
	if err != nil {
		return "", fmt.Errorf("auditlog: decode current version: %w", err)
	}

	var resultPrev compMap
	err = json.Unmarshal(prevVer, &resultPrev, exactNumbers)
	if err != nil {
		return "", fmt.Errorf("auditlog: decode previous version: %w", err)
	}

	if cmp.Equal(resultCur, resultPrev, byValue) {
		return "", nil
	}

	diff := cmp.Diff(resultCur, resultPrev, byValue)
	return diff, nil
}

// NormalizeDiff keeps only the lines of diff that start with + or -: the
// fields that changed.
func (c *Core) NormalizeDiff(diff string) string {
	var result strings.Builder
	for line := range strings.SplitSeq(diff, "\n") {
		if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
			result.WriteString(line)
			result.WriteString("\n")
		}
	}
	return result.String()
}

// payloadData holds parsed JSON as a map for field-level comparison.
type payloadData map[string]any

func unmarshalJSON(data string) (payloadData, error) {
	var result payloadData
	err := json.Unmarshal([]byte(data), &result, exactNumbers)
	if err != nil {
		return nil, fmt.Errorf("auditlog: decode payload: %w", err)
	}
	return result, nil
}

func compareJSON(prev, curr payloadData) map[string]map[string]any {
	changes := make(map[string]map[string]any)
	record := func(key string, oldVal, newVal any) {
		changes[key] = map[string]any{"old_value": oldVal, "new_value": newVal}
	}

	// Changed or newly-added keys (present in curr). Arrays are compared too;
	// a missing prev key yields a nil old_value.
	for key, currValue := range curr {
		prevValue, existed := prev[key]
		if existed && cmp.Equal(prevValue, currValue, byValue) {
			continue
		}
		record(key, prevValue, currValue)
	}

	// Removed keys (present in prev, absent from curr) yield a nil new_value.
	for key, prevValue := range prev {
		if _, exists := curr[key]; exists {
			continue
		}
		record(key, prevValue, nil)
	}

	return changes
}
