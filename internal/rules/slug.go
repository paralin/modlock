package rules

import "github.com/pkg/errors"

// Slug refuses a slug that IsModSlug does not take. The slug of a built mod
// names directories on the player's computer, so whoever reads a build checks
// it before use.
func Slug(slug string) error {
	if !IsModSlug(slug) {
		return errors.Errorf("the slug %q must be lowercase letters, digits and single hyphens", slug)
	}
	return nil
}
