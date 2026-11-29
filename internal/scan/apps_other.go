//go:build !darwin

package scan

import (
	"context"
	"time"
)

// Only macOS records when an app was last opened in a way askclean can read.
func appDirs() []string { return nil }

func appDates(context.Context, string) (used, added time.Time) { return }

func systemApp(string) bool { return false }
