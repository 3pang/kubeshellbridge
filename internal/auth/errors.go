package auth

import "errors"

var (
	ErrDenied  = errors.New("denied")
	ErrLimited = errors.New("limited")
)
