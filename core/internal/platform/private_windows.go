package platform

import "github.com/k1nderground/DistantGaze/core/internal/privatefs"

func preparePrivate(dir string) error { return privatefs.EnsureDir(dir) }
