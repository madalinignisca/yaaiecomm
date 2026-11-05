package product

import (
	"errors"
	"regexp"
	"strings"
)

var (
	// nonAlphanumeric matches anything that is not a letter, digit, or hyphen.
	nonAlphanumeric = regexp.MustCompile(`[^a-z0-9-]+`)
	// multipleHyphens collapses runs of hyphens into one.
	multipleHyphens = regexp.MustCompile(`-{2,}`)
)

// isDuplicateSlug checks if a PostgreSQL error is a unique constraint violation
// on the slug column (error code 23505 = unique_violation).
func isDuplicateSlug(err error) bool {
	if err == nil {
		return false
	}
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	return false
}

// slugify converts a human-readable name into a URL-safe slug.
// Example: "Leather Messenger Bag" -> "leather-messenger-bag"
func slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.ReplaceAll(s, " ", "-")
	s = nonAlphanumeric.ReplaceAllString(s, "")
	s = multipleHyphens.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	return s
}
