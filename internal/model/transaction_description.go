package model

import (
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/errs"
)

// DescriptionMaxRunes caps a transaction's (and a recurring template's) note.
// The SPA's TransactionDialog and RecurringDialog stop typing at the same
// number (web/src/features/transactions/note.ts).
const DescriptionMaxRunes = 2000

func ValidateDescription(description string) error {
	if utf8.RuneCountInString(description) > DescriptionMaxRunes {
		return errs.NewValidation("Validation failed", errs.FieldError{
			Key: "description", Message: "This value is too long.", Code: errs.CodeTooLong,
		})
	}
	return nil
}

// TruncateDescription keeps an imported note within DescriptionMaxRunes: a
// file's long memo should not cost the user the whole row.
func TruncateDescription(description string) string {
	if utf8.RuneCountInString(description) <= DescriptionMaxRunes {
		return description
	}
	return string([]rune(description)[:DescriptionMaxRunes])
}
