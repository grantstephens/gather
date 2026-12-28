package hooks

import (
	validation "github.com/pocketbase/ozzo-validation/v4"
	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/recurrence"
)

// RegisterRecurrenceHooks refuses to save a repeat rule the site cannot expand.
func RegisterRecurrenceHooks(app core.App) {
	app.OnRecordValidate("events").BindFunc(func(e *core.RecordEvent) error {
		rule := e.Record.GetString("recurrence_rule")
		// An unchanged rule passes, so older events can still be moderated.
		if rule != "" && (e.Record.IsNew() || rule != e.Record.Original().GetString("recurrence_rule")) {
			if _, err := recurrence.ParseRule(rule); err != nil {
				return validation.Errors{"recurrence_rule": validation.NewError("validation_invalid_rrule", err.Error())}
			}
			e.Record.Set("recurrence_rule", recurrence.NormalizeRule(rule))
		}
		return e.Next()
	})
}
