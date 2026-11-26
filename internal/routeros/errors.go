package routeros

import (
	"errors"
	"fmt"
)

// Kind classifies transport failures so the UI and scheduler can react.
type Kind string

const (
	KindNetwork     Kind = "network"
	KindAuth        Kind = "auth"
	KindHostKey     Kind = "host_key"
	KindTimeout     Kind = "timeout"
	KindCommand     Kind = "command"
	KindUnsupported Kind = "unsupported"
	KindParse       Kind = "parse"
)

// Error is a classified RouterOS transport error.
type Error struct {
	Kind        Kind
	Op          string
	Message     string
	Err         error
	Fingerprint string // set for host key mismatches
	Command     string // set for command failures (never contains credentials)
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	msg := e.Message
	if msg == "" && e.Err != nil {
		msg = e.Err.Error()
	}
	if e.Command != "" {
		return fmt.Sprintf("routeros %s %q: %s", e.Kind, e.Command, msg)
	}
	return fmt.Sprintf("routeros %s (%s): %s", e.Kind, e.Op, msg)
}

func (e *Error) Unwrap() error { return e.Err }

// IsKind reports whether err is a routeros.Error of the given kind.
func IsKind(err error, kind Kind) bool {
	var re *Error
	if errors.As(err, &re) {
		return re.Kind == kind
	}
	return false
}

// KindOf returns the error class, or "" for foreign errors.
func KindOf(err error) Kind {
	var re *Error
	if errors.As(err, &re) {
		return re.Kind
	}
	if err == nil {
		return ""
	}
	return KindNetwork
}

// NewError builds a classified error.
func NewError(kind Kind, op, message string, err error) *Error {
	return &Error{Kind: kind, Op: op, Message: message, Err: err}
}
