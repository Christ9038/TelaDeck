//go:build !linux

package ort

import "errors"

var errPlatform = errors.New("background removal needs Linux with an NVIDIA GPU")

// Session is only available on Linux.
type Session struct{}

func Open(string, string) (*Session, error) { return nil, errPlatform }

func (*Session) Run(Tensor) (Tensor, error) { return Tensor{}, errPlatform }
