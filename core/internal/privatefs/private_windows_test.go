package privatefs

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func testDescriptor(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.CreateDirectory(name, &sa); err != nil {
		t.Fatal(err)
	}
}
func securityString(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatal("descriptor unavailable", err)
	}
	return sd.String()
}

func TestExplicitPrivateDirectoryAndSharedRejection(t *testing.T) {
	root := t.TempDir()
	user, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(root, "private")
	if err = EnsureDir(private); err != nil {
		t.Fatal(err)
	}
	if err = EnsureDir(private); err != nil {
		t.Fatal("existing genuine private directory rejected", err)
	}
	f, err := os.Open(private)
	if err != nil {
		t.Fatal(err)
	}
	if err = Verify(f, true, true); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	shared := filepath.Join(root, "shared")
	// The current user owns this disposable test directory, but Everyone can
	// read. The production helper must refuse it without rewriting its DACL.
	testDescriptor(t, shared, "O:"+user.String()+"D:P(A;OICI;FA;;;"+user.String()+")(A;OICI;FR;;;WD)")
	before := securityString(t, shared)
	if err = EnsureDir(shared); err == nil {
		t.Fatal("shared directory accepted")
	}
	if after := securityString(t, shared); after != before {
		t.Fatal("shared directory ACL was modified")
	}
	t.Run("group_owner_rejected_when_token_can_assign_it", func(t *testing.T) {
		group := filepath.Join(root, "group-owned")
		sd, err := windows.SecurityDescriptorFromString("O:S-1-5-32-544D:P(A;OICI;FA;;;" + user.String() + ")")
		if err != nil {
			t.Fatal(err)
		}
		sa := windows.SecurityAttributes{SecurityDescriptor: sd, Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{}))}
		name, err := windows.UTF16PtrFromString(group)
		if err != nil {
			t.Fatal(err)
		}
		if err = windows.CreateDirectory(name, &sa); err != nil {
			if err == windows.ERROR_INVALID_OWNER || err == windows.ERROR_ACCESS_DENIED {
				t.Skip("ordinary token cannot assign Administrators group ownership")
			}
			t.Fatal(err)
		}
		before := securityString(t, group)
		if err = EnsureDir(group); err == nil {
			t.Fatal("group-owned directory accepted")
		}
		if securityString(t, group) != before {
			t.Fatal("group-owned directory was silently adopted")
		}
	})
	t.Run("reparse_rejected", func(t *testing.T) {
		link := filepath.Join(root, "link")
		if err := os.Symlink(private, link); err != nil {
			t.Skip("symbolic-link creation unavailable to this Windows token")
		}
		if err := EnsureDir(link); err == nil {
			t.Fatal("reparse directory accepted")
		}
	})
}

func TestHandleRelativePrivateCreation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "root")
	if err := EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	parent, err := r.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	child, err := CreateAt(parent, "child", true)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if err = Verify(child, true, true); err != nil {
		t.Fatal(err)
	}
	f, err := CreateAt(child, "entry.pending", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("synthetic\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err = f.Sync(); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	existing, err := r.Open(filepath.Join("child", "entry.pending"))
	if err != nil {
		t.Fatal(err)
	}
	defer existing.Close()
	if err = Verify(existing, false, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"..", "../escape", "a/b", "entry:alternate"} {
		if f, err = CreateAt(parent, name, false); err == nil {
			f.Close()
			t.Fatal("invalid child name accepted", name)
		}
	}
}
