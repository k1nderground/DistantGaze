package privatefs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func currentUser() (*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return nil, errors.New("private storage: process user unavailable")
	}
	return user.User.Sid, nil
}

func descriptor(dir bool) (*windows.SECURITY_DESCRIPTOR, error) {
	sid, err := currentUser()
	if err != nil {
		return nil, err
	}
	flags := ""
	if dir {
		flags = "OICI"
	}
	// The token's default owner can be a group on elevated Windows. Set the
	// actual user SID and protected DACL together, at object creation.
	return windows.SecurityDescriptorFromString("O:" + sid.String() + "D:P(A;" + flags + ";FA;;;" + sid.String() + ")")
}

// Verify an already-open object, not a path that could refer to a different
// object. Existing shared/group-owned objects are never altered.
func Verify(f *os.File, dir, protected bool) error {
	sid, err := currentUser()
	if err != nil {
		return err
	}
	h := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return fmt.Errorf("private storage: object attributes: %w", err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir {
		return errors.New("private storage: wrong object type or reparse point")
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("private storage: security descriptor: %w", err)
	}
	if sd == nil {
		return errors.New("private storage: security descriptor unavailable")
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(sid) {
		return errors.New("private storage: owner is not process user")
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PRESENT == 0 || protected && control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("private storage: protected DACL required")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount == 0 {
		return errors.New("private storage: owner-only DACL required")
	}
	// FILE_ALL_ACCESS = standard required rights, synchronize, and all
	// file-specific rights. Accept equivalent owner-only ACE arrangements.
	const full = uint32(windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff)
	var effective, inheritedFiles, inheritedDirs uint32
	for i := uint16(0); i < acl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(acl, uint32(i), &ace); err != nil || ace == nil ||
			ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
			uintptr(ace.Header.AceSize) < unsafe.Offsetof(ace.SidStart)+8 {
			return errors.New("private storage: unsupported DACL entry")
		}
		trustee := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !trustee.IsValid() || uintptr(trustee.Len())+unsafe.Offsetof(ace.SidStart) > uintptr(ace.Header.AceSize) || !trustee.Equals(sid) {
			return errors.New("private storage: DACL is not owner-only")
		}
		mask := uint32(ace.Mask)
		if mask&windows.GENERIC_ALL != 0 {
			mask |= full
		}
		flags := ace.Header.AceFlags
		if flags&windows.INHERIT_ONLY_ACE == 0 {
			effective |= mask
		}
		if flags&windows.NO_PROPAGATE_INHERIT_ACE == 0 {
			if flags&windows.OBJECT_INHERIT_ACE != 0 {
				inheritedFiles |= mask
			}
			if flags&windows.CONTAINER_INHERIT_ACE != 0 {
				inheritedDirs |= mask
			}
		}
	}
	if effective&full != full || dir && (inheritedFiles&full != full || inheritedDirs&full != full) {
		return errors.New("private storage: owner access or child inheritance incomplete")
	}
	runtime.KeepAlive(sd)
	runtime.KeepAlive(f)
	return nil
}

// EnsureDir creates only the final leaf with explicit security attributes.
// It does not repair or adopt a pre-existing, less-private directory.
func EnsureDir(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("private storage: cannot create parent")
	}
	sd, err := descriptor(true)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errors.New("private storage: invalid directory name")
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err = windows.CreateDirectory(name, &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return fmt.Errorf("private storage: create directory: %w", err)
	}
	runtime.KeepAlive(sd)
	h, err := windows.CreateFile(name, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("private storage: open directory: %w", err)
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	return Verify(f, true, true)
}

// CreateAt is the exclusive, handle-relative counterpart used for private
// journal children. A single validated leaf and a Root-opened parent keep
// creation within the anchored storage even on Windows.
func CreateAt(parent *os.File, name string, dir bool) (*os.File, error) {
	if name == "" || name == "." || name == ".." || !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, "/\\:") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return nil, errors.New("private storage: invalid child name")
	}
	sd, err := descriptor(dir)
	if err != nil {
		return nil, err
	}
	leaf, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, errors.New("private storage: invalid child name")
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(parent.Fd()), ObjectName: leaf, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE, SecurityDescriptor: sd}
	oa.Length = uint32(unsafe.Sizeof(oa))
	options := uint32(windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_OPEN_REPARSE_POINT | windows.FILE_NON_DIRECTORY_FILE)
	// FILE_GENERIC_WRITE does not include FILE_READ_ATTRIBUTES. The same
	// freshly created handle must support the verification before any bytes.
	access := uint32(windows.FILE_GENERIC_WRITE | windows.FILE_READ_ATTRIBUTES | windows.READ_CONTROL | windows.SYNCHRONIZE)
	attrs := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if dir {
		options = windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_OPEN_REPARSE_POINT | windows.FILE_DIRECTORY_FILE
		access = windows.FILE_GENERIC_READ | windows.READ_CONTROL | windows.SYNCHRONIZE
	}
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access, &oa, &status, nil, attrs, windows.FILE_SHARE_READ, windows.FILE_CREATE, options, 0, 0)
	runtime.KeepAlive(parent)
	runtime.KeepAlive(sd)
	runtime.KeepAlive(leaf)
	if err != nil {
		var st windows.NTStatus
		if errors.As(err, &st) && st == windows.STATUS_OBJECT_NAME_COLLISION {
			return nil, os.ErrExist
		}
		return nil, fmt.Errorf("private storage: create child: %w", err)
	}
	f := os.NewFile(uintptr(h), name)
	if err = Verify(f, dir, true); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
