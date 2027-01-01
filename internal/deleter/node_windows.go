package deleter

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

	supportsPosixDelete = 0x400      // FILE_SUPPORTS_POSIX_UNLINK_RENAME
	nameSurrogate       = 0x20000000 // In the tags of what stands for another path.
)

var (
	errInUse         = errors.New("è in uso")
	errUnknownFolder = errors.New("tipo di cartella non riconosciuto")
)

// node is an open file, folder or link.
type node struct {
	handle     windows.Handle
	file       *os.File // Owner of handle, only for a folder.
	attributes uint32
	tag        uint32
	size       int64 // Bytes really occupied on disk.
	links      uint32
}

// newNode takes the ownership of handle, also when it fails.
func newNode(handle windows.Handle) (node, error) {
	n := node{handle: handle}
	var tag struct{ attributes, tag uint32 } // FILE_ATTRIBUTE_TAG_INFO
	err := windows.GetFileInformationByHandleEx(handle, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)), uint32(unsafe.Sizeof(tag)))
	var standard struct { // FILE_STANDARD_INFO
		allocationSize, endOfFile int64
		links                     uint32
		deletePending, directory  bool
	}
	if err == nil {
		err = windows.GetFileInformationByHandleEx(handle, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&standard)), uint32(unsafe.Sizeof(standard)))
	}
	if err != nil {
		windows.CloseHandle(handle)
		return node{}, err
	}
	n.attributes, n.tag, n.size, n.links = tag.attributes, tag.tag, standard.allocationSize, standard.links
	if n.isFolder() {
		n.file = os.NewFile(uintptr(handle), "folder")
	}
	return n, nil
}

// isFolder reports whether the node is a folder that can be entered.
func (n node) isFolder() bool {
	return n.attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && n.attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

// isLink recognizes symbolic links, junctions and mounted volumes.
func (n node) isLink() bool {
	return n.attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && n.tag&nameSurrogate != 0
}

func (n node) close() {
	if n.file != nil {
		n.file.Close()
	} else {
		windows.CloseHandle(n.handle)
	}
}

// list returns the content of a folder. It can return some entries with an error.
func (n node) list() ([]fs.DirEntry, error) {
	// Otherwise a second list would start where the first one ended.
	if _, err := n.file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return n.file.ReadDir(-1)
}

// openEntry opens something by its name in an open folder, without following it
// if it is a link. While it is open nobody else can use it, except a folder.
func openEntry(parent node, entry fs.DirEntry, access uint32) (node, error) {
	name := entry.Name()
	if name == "" || strings.ContainsAny(name, `\/`) {
		return node{}, fs.ErrInvalid
	}
	share := uint32(0)
	if entry.IsDir() {
		access |= windows.FILE_LIST_DIRECTORY
		share = shareAll
	}
	ntName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return node{}, err
	}
	// No OBJ_CASE_INSENSITIVE: a folder can hold both "a" and "A".
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: parent.handle, ObjectName: ntName}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, access|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, &attributes, &windows.IO_STATUS_BLOCK{}, nil, 0,
		share, windows.FILE_OPEN, windows.FILE_OPEN_REPARSE_POINT|windows.FILE_OPEN_FOR_BACKUP_INTENT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return node{}, plain(err)
	}
	return newNode(handle)
}

// remove deletes what the handle has open: a link and not its target, a folder
// only if it is empty. The name disappears at once.
func remove(handle windows.Handle) error {
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE)
	return plain(windows.NtSetInformationFile(handle, &windows.IO_STATUS_BLOCK{}, (*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)), windows.FileDispositionInformationEx))
}

// rename gives a new name to an open folder, which stays where it is. It fails
// if something inside is open, and never replaces anything.
func rename(handle windows.Handle, name string) error {
	type information struct { // FILE_RENAME_INFORMATION
		replaceIfExists uint32
		rootDirectory   windows.Handle
		nameLength      uint32
		name            [64]uint16
	}
	text, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	var info information
	if len(text) > len(info.name) {
		return fs.ErrInvalid
	}
	info.nameLength = uint32(2 * copy(info.name[:], text[:len(text)-1]))
	return plain(windows.NtSetInformationFile(handle, &windows.IO_STATUS_BLOCK{}, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), windows.FileRenameInformation))
}

// plain turns an error of the NT functions into one that errors.Is knows.
func plain(err error) error {
	var status windows.NTStatus
	if errors.As(err, &status) {
		return status.Errno()
	}
	return err
}

func inUse(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, errInUse)
}
