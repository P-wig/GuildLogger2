package routes

import (
	"reflect"
	"testing"
)

func TestSanitizeParticipants(t *testing.T) {
	allowed := map[string]struct{}{"1": {}, "2": {}, "3": {}}

	t.Run("keeps members, trims, and de-duplicates", func(t *testing.T) {
		kept, rejected := sanitizeParticipants([]string{" 1 ", "2", "1", "", "  "}, allowed)
		if !reflect.DeepEqual(kept, []string{"1", "2"}) || rejected != 0 {
			t.Fatalf("kept=%v rejected=%d", kept, rejected)
		}
	})

	t.Run("counts distinct non-members once", func(t *testing.T) {
		kept, rejected := sanitizeParticipants([]string{"1", "999", "999", "888"}, allowed)
		if !reflect.DeepEqual(kept, []string{"1"}) || rejected != 2 {
			t.Fatalf("kept=%v rejected=%d", kept, rejected)
		}
	})

	t.Run("nil input yields an empty non-nil slice", func(t *testing.T) {
		kept, rejected := sanitizeParticipants(nil, allowed)
		if kept == nil || len(kept) != 0 || rejected != 0 {
			t.Fatalf("kept=%#v rejected=%d", kept, rejected)
		}
	})
}
