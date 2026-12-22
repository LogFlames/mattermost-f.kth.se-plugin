package kvutil

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

type testLister struct {
	keys  []string
	calls int
}

func (l *testLister) KVList(page, perPage int) ([]string, *model.AppError) {
	l.calls++
	start := page * perPage
	if start >= len(l.keys) {
		return nil, nil
	}
	end := min(start+perPage, len(l.keys))
	return append([]string(nil), l.keys[start:end]...), nil
}

func TestListKeysCollectsPrefixAcrossPagesInStableOrder(t *testing.T) {
	keys := make([]string, 0, 7)
	for _, key := range []string{"z_job", "other", "a_job", "job_2", "job_1", "x", "job_3"} {
		keys = append(keys, key)
	}
	api := &testLister{keys: keys}
	got, err := ListKeys(api, "job_", 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"job_1", "job_2", "job_3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if api.calls != 4 {
		t.Fatalf("made %d pages, want 4 including the terminating page", api.calls)
	}
}

func TestListKeysRejectsInvalidPageSize(t *testing.T) {
	if _, err := ListKeys(&testLister{}, "", 0); err == nil {
		t.Fatal("expected invalid page size error")
	}
}

func TestListKeysPreservesAPIError(t *testing.T) {
	want := model.NewAppError("KVList", "failed", nil, "", 500)
	api := failingLister{err: want}
	if _, err := ListKeys(api, "job_", 10); err == nil {
		t.Fatal("expected KVList error")
	} else if !errors.Is(err, want) {
		t.Fatalf("error %v does not wrap API failure", err)
	}
}

type failingLister struct{ err *model.AppError }

func (l failingLister) KVList(int, int) ([]string, *model.AppError) { return nil, l.err }

func ExampleListKeys() {
	api := &testLister{keys: []string{"job_b", "other", "job_a"}}
	keys, err := ListKeys(api, "job_", 2)
	fmt.Println(keys, err)
	// Output: [job_a job_b] <nil>
}
