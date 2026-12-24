package publish

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/internal/fileretry"
	"github.com/paralin/modlock/internal/plaintext"
	"github.com/pkg/errors"
)

// linkRedeemPath trades a code for a link's key.
const linkRedeemPath = "/api/link/redeem"

const (
	// linkSuffix ends the name of a saved link's file.
	linkSuffix = ".link.json"
	// inboxSuffix ends the name of the file with a mod's playtest inbox.
	inboxSuffix = ".inbox.json"
)

// Links keeps the saved playtest links, one private file for each mod.
type Links struct {
	// Dir is the directory with the links.
	Dir string
}

// Redeem trades code for a link at origin and saves it, replacing an earlier
// link to the same mod and that link's place in the events.
func (l *Links) Redeem(ctx context.Context, origin, code string) (*Link, error) {
	// Trade the code for a key.
	if err := checkOrigin(origin); err != nil {
		return nil, err
	}
	body, err := (&LinkRedeem{Code: strings.TrimSpace(code)}).MarshalVT()
	if err != nil {
		return nil, err
	}
	answer := &LinkKey{}
	if err := (&Hyperline{Origin: origin}).send(ctx, linkRedeemPath, "", body, answer); err != nil {
		return nil, err
	}

	// The slug names the link's files, so take only a valid one.
	if answer.GetKey() == "" {
		return nil, errors.Errorf("%s answered without a key", origin)
	}
	if err := check.Slug(answer.GetSlug()); err != nil {
		return nil, errors.Wrap(err, "read the link")
	}

	// Save the link, and start its events where the service made the key.
	link := &Link{
		Origin:     origin,
		Key:        answer.GetKey(),
		Slug:       answer.GetSlug(),
		ModName:    plaintext.Line(answer.GetModName()),
		Repository: plaintext.Line(answer.GetRepository()),
	}
	if err := writePrivate(l.path(link.GetSlug(), linkSuffix), link); err != nil {
		return nil, errors.Wrap(err, "save the link")
	}
	inbox := &PlaytestInbox{Position: answer.GetPosition()}
	if err := writePrivate(l.path(link.GetSlug(), inboxSuffix), inbox); err != nil {
		return nil, errors.Wrap(err, "save the link's place in the events")
	}
	return link, nil
}

// Open returns the saved link to the mod slug, or nil when there is none.
func (l *Links) Open(slug string) (*Link, error) {
	// The slug names the file.
	if err := check.Slug(slug); err != nil {
		return nil, err
	}
	link := &Link{}
	found, err := readPrivate(l.path(slug, linkSuffix), link)
	if err != nil {
		return nil, errors.Wrap(err, "read the link to "+slug)
	}
	if !found {
		return nil, nil
	}
	return link, nil
}

// Slugs lists the linked mods in order.
func (l *Links) Slugs() ([]string, error) {
	// Read the directory, which the first link creates.
	entries, err := os.ReadDir(l.Dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, errors.Wrap(err, "list the linked mods")
	}

	// Take the slug from each link's file name.
	var slugs []string
	for _, entry := range entries {
		if slug, ok := strings.CutSuffix(entry.Name(), linkSuffix); ok {
			slugs = append(slugs, slug)
		}
	}
	return slugs, nil
}

// path names the file of the mod slug that ends in suffix.
func (l *Links) path(slug, suffix string) string {
	return filepath.Join(l.Dir, slug+suffix)
}

// readPrivate reads the JSON message saved at path into message, and reports
// whether there is one.
func readPrivate(path string, message interface{ UnmarshalJSON([]byte) error }) (bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, message.UnmarshalJSON(data)
}

// writePrivate saves message at path as JSON that only this user can read. It
// replaces the file whole, so a reader or a crash never finds half of it.
func writePrivate(path string, message interface{ MarshalJSON() ([]byte, error) }) error {
	// Stage the file, which CreateTemp makes private.
	data, err := message.MarshalJSON()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	staged, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())

	// Write it to disk before it replaces the previous file.
	_, err = staged.Write(append(data, '\n'))
	if err == nil {
		err = staged.Sync()
	}
	if closed := staged.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return fileretry.Rename(staged.Name(), path)
}
