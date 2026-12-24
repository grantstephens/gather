// Package access applies the collections' API rules in custom routes, which
// read records directly and would otherwise skip them.
package access

import (
	"errors"

	"github.com/pocketbase/pocketbase/core"
)

// ErrHidden is returned for an event the caller may not see.
var ErrHidden = errors.New("event is not visible to this caller")

// Event returns the event if the request in info could view it through the
// collection API.
func Event(app core.App, info *core.RequestInfo, id string) (*core.Record, error) {
	record, err := app.FindRecordById("events", id)
	if err != nil {
		return nil, err
	}
	ok, err := app.CanAccessRecord(record, info, record.Collection().ViewRule)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrHidden
	}
	return record, nil
}
