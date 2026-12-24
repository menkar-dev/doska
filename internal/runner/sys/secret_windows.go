package sys

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi     = windows.NewLazySystemDLL("advapi32.dll")
	credReadW  = advapi.NewProc("CredReadW")
	credWriteW = advapi.NewProc("CredWriteW")
	credDelete = advapi.NewProc("CredDeleteW")
	credFree   = advapi.NewProc("CredFree")
)

const (
	credGeneric      = 1
	credLocalMachine = 2 // переживает перезагрузку, на другие машины не уезжает
)

// credential — CREDENTIALW.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

func credErr(op string, err error) error {
	if errors.Is(err, windows.ERROR_NOT_FOUND) {
		return ErrNoSecret
	}
	return fmt.Errorf("%w: %s: %v", ErrNoStore, op, err)
}

func (s Secrets) loadSystem() ([]byte, error) {
	t, err := windows.UTF16PtrFromString(s.Target)
	if err != nil {
		return nil, err
	}
	var c *credential
	if ok, _, err := credReadW.Call(uintptr(unsafe.Pointer(t)), credGeneric, 0, uintptr(unsafe.Pointer(&c))); ok == 0 {
		return nil, credErr("read", err)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(c)))
	if c.CredentialBlobSize == 0 {
		return nil, ErrNoSecret
	}
	return append([]byte(nil), unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize)...), nil
}

func (s Secrets) saveSystem(b []byte) error {
	t, err := windows.UTF16PtrFromString(s.Target)
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return errors.New("empty credential")
	}
	user, _ := windows.UTF16PtrFromString("doska-runner")
	c := credential{Type: credGeneric, TargetName: t, CredentialBlobSize: uint32(len(b)), CredentialBlob: &b[0],
		Persist: credLocalMachine, UserName: user}
	if ok, _, err := credWriteW.Call(uintptr(unsafe.Pointer(&c)), 0); ok == 0 {
		return credErr("write", err)
	}
	return nil
}

func (s Secrets) deleteSystem() error {
	t, err := windows.UTF16PtrFromString(s.Target)
	if err != nil {
		return err
	}
	if ok, _, err := credDelete.Call(uintptr(unsafe.Pointer(t)), credGeneric, 0); ok == 0 {
		if err = credErr("delete", err); !errors.Is(err, ErrNoSecret) {
			return err
		}
	}
	return nil
}

func ownerSID() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid, nil
}

// makePrivate оставляет в списке доступа одного владельца и обрывает наследование от каталога.
func makePrivate(name string) error {
	sid, err := ownerSID()
	if err != nil {
		return err
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.SET_ACCESS,
		Trustee:           windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}}, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func checkPrivate(name string) error {
	sid, err := ownerSID()
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	open := fmt.Errorf("%s is open to other users: delete it and run doska-runner login again", name)
	if acl == nil {
		return open
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE && !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(sid) {
			return open
		}
	}
	return nil
}
