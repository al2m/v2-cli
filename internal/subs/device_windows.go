//go:build windows

package subs

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func deviceOS() string { return "Windows" }

func osVersion() string {
	v := windows.RtlGetVersion()
	if v == nil || v.MajorVersion == 0 {
		return "10.0"
	}
	return fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
