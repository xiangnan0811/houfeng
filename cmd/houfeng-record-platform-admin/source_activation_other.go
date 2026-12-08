//go:build !linux

package main

import "context"

func runSourceActivationParticipant(context.Context) error { return errSourceComposeEnrollment }
