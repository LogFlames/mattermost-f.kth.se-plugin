// Package kvutil provides safe helpers for reading Mattermost plugin KV keys.
package kvutil

import (
	"fmt"
	"sort"

	"github.com/mattermost/mattermost/server/public/model"
)

type lister interface {
	KVList(page, perPage int) ([]string, *model.AppError)
}

// ListKeys collects keys with prefix before callers mutate plugin KV state.
// KVList uses offset pagination, so callers should not delete keys while
// iterating its pages.
func ListKeys(api lister, prefix string, pageSize int) ([]string, error) {
	if pageSize <= 0 {
		return nil, fmt.Errorf("KV page size must be positive")
	}
	var result []string
	for page := 0; ; page++ {
		keys, appErr := api.KVList(page, pageSize)
		if appErr != nil {
			return nil, fmt.Errorf("list plugin KV keys: %w", appErr)
		}
		for _, key := range keys {
			if len(prefix) == 0 || hasPrefix(key, prefix) {
				result = append(result, key)
			}
		}
		if len(keys) < pageSize {
			break
		}
	}
	sort.Strings(result)
	return result, nil
}

func hasPrefix(value, prefix string) bool {
	return len(value) >= len(prefix) && value[:len(prefix)] == prefix
}
