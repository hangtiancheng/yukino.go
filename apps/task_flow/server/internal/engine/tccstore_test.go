package engine

import (
	"testing"

	"github.com/hangtiancheng/yukino.go/apps/task_flow/server/internal/model/po"
	"github.com/hangtiancheng/yukino.go/components/tcc"
)

func TestInvalidComponentJournalCannotSettle(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"a":{"componentID":"b","tryStatus":"successful"}}`,
		`{"a":{"componentID":"a","tryStatus":"unknown"}}`,
		`{"a":null}`,
	} {
		t.Run(body, func(t *testing.T) {
			if _, err := recordToTransaction(&po.TXRecord{Status: tcc.TXHanging.String(), ComponentTryStatuses: body}); err == nil {
				t.Error("accepted invalid journal")
			}
		})
	}
}
