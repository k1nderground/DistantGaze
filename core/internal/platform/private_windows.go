package platform

import (
	"golang.org/x/sys/windows"
	"os"
)

// Portable folders may inherit permissions from shared media. Require a
// user-owned directory on a filesystem that can protect its children.
func ownerOnly(dir string, _ os.FileInfo) bool {
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || !owner.Equals(token.User.Sid) {
		return false
	}
	private, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + token.User.Sid.String() + ")")
	if err != nil {
		return false
	}
	acl, _, err := private.DACL()
	if err != nil {
		return false
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil) == nil
}
