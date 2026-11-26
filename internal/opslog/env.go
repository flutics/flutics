package opslog

import "os"

func init() {
	osGetenv = os.Getenv
}
