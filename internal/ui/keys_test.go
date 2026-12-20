package ui

import (
	"testing"

	"fyne.io/fyne/v2"
)

func TestIsDeleteKey(t *testing.T) {
	for _, tc := range []struct {
		k    fyne.KeyName
		goos string
		want bool
	}{
		{fyne.KeyDelete, "linux", true},
		{fyne.KeyDelete, "windows", true},
		{fyne.KeyDelete, "darwin", true},
		{fyne.KeyBackspace, "darwin", true},
		{fyne.KeyBackspace, "linux", false},
		{fyne.KeyBackspace, "windows", false},
		{fyne.KeyReturn, "linux", false},
	} {
		if got := isDeleteKey(tc.k, tc.goos); got != tc.want {
			t.Errorf("%s sous %s : %v", tc.k, tc.goos, got)
		}
	}
}
