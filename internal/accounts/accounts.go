// Package accounts keeps the accounts of a hosted site: who they are, the links
// and sessions that lead to them, and each one's boards.
package accounts

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// How long a link works, and a session that is not used.
const (
	InviteLasts  = 7 * 24 * time.Hour
	DeviceLasts  = 15 * time.Minute
	SessionLasts = 180 * 24 * time.Hour
)

// renewEvery keeps a page that polls from writing each time.
const renewEvery = 24 * time.Hour

const maxName = 64

var (
	ErrNameTaken = errors.New("another account has this name")
	ErrBadName   = errors.New("give a name of 1 to 64 characters, on one line")
	ErrNoAccount = errors.New("there is no such account")
	// ErrBadLink does not tell a used link from an expired or invented one.
	ErrBadLink   = errors.New("the link does not work, or not any more")
	ErrNoSession = errors.New("there is no such session")
	// ErrChanged reports a document that is no longer the one that was read.
	ErrChanged = errors.New("the boards changed meanwhile")
)

// Account is a person's place on the site, however they sign in.
type Account struct {
	ID      int64
	Name    string
	Created time.Time
	// LastSeen is zero while no device is signed in.
	LastSeen time.Time
}

// Session is a device that is signed in.
type Session struct {
	ID      int64
	Account Account
	Device  string
	Created time.Time
	Seen    time.Time
	// Renewed is set when the device should be given its token again, to keep it
	// for longer.
	Renewed bool
}

func checkName(name string) error {
	if strings.TrimSpace(name) != name || name == "" || !utf8.ValidString(name) ||
		utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return ErrBadName
	}
	return nil
}

// newToken is a secret that cannot be guessed, so a fast hash is enough to
// store it.
func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashOf(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
