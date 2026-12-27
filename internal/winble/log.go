package winble

import "log/slog"

func logger() *slog.Logger {
	return slog.With("component", "winble")
}
