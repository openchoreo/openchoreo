// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package logger

import (
	"context"
	"log/slog"
)

type contextKey string

const loggerKey contextKey = "logger"

func WithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey, logger)
}

func GetLogger(ctx context.Context) *slog.Logger {
	logger, ok := ctx.Value(loggerKey).(*slog.Logger)
	if !ok {
		return slog.Default()
	}
	return logger
}

type subjectKey struct{}

type subject struct {
	id, issuer, actorType string
}

func withSubjectHolder(ctx context.Context) context.Context {
	return context.WithValue(ctx, subjectKey{}, &subject{})
}

// SetSubject records the authenticated subject for the access log line of the current
// request. It does nothing when no access logger wraps the request.
func SetSubject(ctx context.Context, id, issuer, actorType string) {
	if s, ok := ctx.Value(subjectKey{}).(*subject); ok {
		s.id, s.issuer, s.actorType = id, issuer, actorType
	}
}

func subjectFrom(ctx context.Context) *subject {
	s, _ := ctx.Value(subjectKey{}).(*subject)
	return s
}
