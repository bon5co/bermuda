package herdrtest

import "os"

func envOf(k string) string { return os.Getenv(k) }
