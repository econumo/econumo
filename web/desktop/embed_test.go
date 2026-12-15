package desktopweb

import (
	"io/fs"
	"testing"
)

func TestFS_PlaceholderIsNotABuild(t *testing.T) {
	sub, ok := FS()
	if sub == nil {
		t.Fatal("FS returned a nil fs")
	}
	if _, err := fs.Stat(sub, "index.html"); err == nil {
		if !ok {
			t.Fatal("index.html embedded but FS reported no build")
		}
		t.Skip("real chooser build present in web/desktop/dist")
	}
	if ok {
		t.Fatal("FS reported a real build for a placeholder-only embed")
	}
}
