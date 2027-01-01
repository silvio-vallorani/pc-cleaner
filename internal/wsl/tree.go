package wsl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/inventory"
)

// dir is a folder of the distribution.
type dir struct {
	path     string
	children []*dir
	size     int64    // Bytes of the folder itself and of its files with only one name.
	modified int64    // Newest file, in nanoseconds.
	links    []uint64 // Files with more than one name, by inode.
	files    map[string]int64

	unreadable bool
	mount      bool // Another file system starts here: it is left out.
	git, head  bool // It contains .git, or a file called HEAD.
}

// link is a file with more than one name.
type link struct {
	size, modified int64
	names          int // In the whole file system.
}

// tree is the content of a distribution. The names of the files are kept only
// inside the home folder, where the repositories are.
type tree struct {
	root, home string
	// whole is false if root is only one folder of the distribution. Then outside
	// lists the folders that are not in it.
	whole    bool
	outside  func(name string) ([]fs.DirEntry, error)
	dirs     map[string]*dir
	links    map[uint64]link
	mounts   map[string]bool
	symlinks []inventory.Link // Without the distribution.
	software catalog.Software
	packages bool // A list of installed packages was found.
}

// lastRead is read after everything else, to recognize an interrupted answer:
// a missing program would turn its data into a proposal.
const lastRead = "/dev/null"

var errInterrupted = errors.New("la lettura delle cartelle si è interrotta")

// findArgs reads everything below root without leaving its file system. The
// paths are arguments and results, never part of a shell command.
func findArgs(root string) []string {
	const fields = ` %b %n %i %T@ %p\0`
	return []string{"find", root, lastRead, "-xdev",
		"(", "-type", "d", "(", "!", "-readable", "-o", "!", "-executable", ")", "-printf", "x" + fields, "-prune", ")",
		"-o", "-type", "l", "-printf", "%y" + fields + `%l\0`,
		"-o", "-printf", "%y" + fields}
}

func newTree(root, home string, mounts map[string]bool) *tree {
	return &tree{root: root, home: home, whole: true, dirs: map[string]*dir{}, links: map[uint64]link{}, mounts: mounts}
}

// read adds the output of find. It calls report with each folder and what was
// just read directly inside it.
func (t *tree) read(r io.Reader, report func(path string, files int, size int64)) error {
	in := bufio.NewReaderSize(r, 1<<16)
	var last, name string
	var files int
	var total int64
	for {
		record, err := in.ReadString(0)
		if err == io.EOF && record == "" {
			break
		}
		if err == io.EOF { // The last record is not complete.
			return errInterrupted
		}
		if err != nil {
			return err
		}
		var size int64
		name, size, err = t.add(record[:len(record)-1])
		if err != nil {
			return err
		}
		if strings.HasPrefix(record, "l ") { // The target follows, as a record of its own.
			target, err := in.ReadString(0)
			if err == io.EOF {
				return errInterrupted
			}
			if err != nil {
				return err
			}
			if parent := t.dirs[path.Dir(name)]; parent != nil && !parent.mount {
				t.symlinks = append(t.symlinks, inventory.Link{Path: name, Target: target[:len(target)-1]})
			}
		}
		if parent := path.Dir(name); parent != last {
			if files > 0 {
				report(last, files, total)
			}
			last, files, total = parent, 0, 0
		}
		files++
		total += size
	}
	if files > 0 {
		report(last, files, total)
	}
	if t.dirs[t.root] == nil || name != lastRead {
		return errInterrupted
	}
	return nil
}

func (t *tree) add(record string) (name string, size int64, err error) {
	fields := strings.SplitN(record, " ", 6)
	if len(fields) != 6 {
		return "", 0, fmt.Errorf("risposta di find non prevista: %.80q", record)
	}
	kind, name := fields[0], fields[5]
	blocks, err1 := strconv.ParseInt(fields[1], 10, 64)
	names, err2 := strconv.Atoi(fields[2])
	inode, err3 := strconv.ParseUint(fields[3], 10, 64)
	seconds, err4 := strconv.ParseFloat(fields[4], 64)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return "", 0, err
	}
	size = blocks * 512
	modified := int64(seconds * float64(time.Second))

	// Everything in /mnt belongs to other file systems. What is below a folder
	// that was left out has no parent here, so it is left out too.
	parent := t.dirs[path.Dir(name)]
	if name == t.root {
		parent = nil
	} else if parent == nil || parent.mount || t.whole && name == path.Join(t.root, "mnt") {
		return name, 0, nil
	}
	base := path.Base(name)
	if parent != nil && base == ".git" && kind != "l" {
		parent.git = true
	}
	t.addSoftware(parent, base, kind)

	if kind == "d" || kind == "x" {
		d := &dir{path: name, size: size, unreadable: kind == "x"}
		if t.mounts[name] && name != t.root {
			*d = dir{path: name, mount: true}
			size = 0
		}
		t.dirs[name] = d
		if parent != nil {
			parent.children = append(parent.children, d)
		}
		return name, size, nil
	}
	if parent == nil {
		return "", 0, errors.New("la cartella da leggere è un file")
	}
	if kind != "f" {
		modified = 0
	} else if base == "HEAD" {
		parent.head = true
	}
	if within(name, t.home) {
		if parent.files == nil {
			parent.files = map[string]int64{}
		}
		parent.files[base] = size
	}
	if names > 1 {
		t.links[inode] = link{size, modified, names}
		parent.links = append(parent.links, inode)
	} else {
		parent.size += size
		parent.modified = max(parent.modified, modified)
	}
	return name, size, nil
}

// addSoftware recognizes what is installed from the names of the files. Every
// folder of programs counts, in PATH or not: when in doubt a program is
// installed, so its data is not a proposal.
func (t *tree) addSoftware(parent *dir, name, kind string) {
	if parent == nil {
		return
	}
	isDir := kind == "d" || kind == "x"
	switch path.Base(parent.path) {
	case "bin", "sbin", "games", "shims", "remote-cli": // The last one is of editors open from Windows.
		if !isDir {
			t.software.Commands = append(t.software.Commands, name)
		}
	case "extensions":
		if isDir && path.Dir(path.Dir(parent.path)) == t.home {
			t.software.Extensions = append(t.software.Extensions, name)
		}
	}
	switch parent.path {
	case path.Join(t.root, "var/lib/dpkg/info"):
		if pkg, ok := strings.CutSuffix(name, ".list"); ok {
			t.packages = true
			t.software.Names = append(t.software.Names, pkg)
		}
	case path.Join(t.root, "var/lib/pacman/local"):
		t.packages = true
		t.software.Names = append(t.software.Names, name)
	case path.Join(t.root, "opt"), path.Join(t.root, "snap"), path.Join(t.root, "usr/share/applications"):
		t.software.Names = append(t.software.Names, name)
	}
}

// installed returns the programs of the distribution. If something prevents
// finding one, the result is incomplete and the second value says what.
func (t *tree) installed() (catalog.Software, string) {
	software, missing := t.software, ""
	if !t.packages {
		missing = "l'elenco dei pacchetti installati"
	}
	sources := []string{t.home}
	for _, p := range []string{"bin", "usr/bin", "usr/sbin", "usr/local", "opt", "snap/bin"} {
		sources = append(sources, path.Join(t.root, p))
	}
	for _, d := range t.dirs {
		if (d.unreadable || d.mount) && slices.ContainsFunc(sources, func(s string) bool { return within(d.path, s) || within(s, d.path) }) &&
			(missing == "" || d.path < missing) {
			missing = d.path
		}
	}
	software.Incomplete = missing != ""
	return software, missing
}

type measurement struct {
	size int64
	// exclusive is the part of size that deleting the folder would free.
	exclusive int64
	modified  time.Time
	state     inventory.ReadState
	shared    bool
}

// measure adds up a folder, without the folders in skip and their content. The
// files with more names that are in counted only make the result shared. It
// returns the inodes of the others.
func (t *tree) measure(d *dir, skip map[*dir]bool, counted map[uint64]bool) (measurement, []uint64) {
	m := measurement{state: inventory.ReadComplete}
	var modified int64
	met := map[uint64]int{}
	var visit func(*dir)
	visit = func(d *dir) {
		m.size += d.size
		m.exclusive += d.size
		modified = max(modified, d.modified)
		for _, inode := range d.links {
			met[inode]++
		}
		if d.unreadable {
			m.state = inventory.ReadPartial
		}
		for _, child := range d.children {
			if !skip[child] {
				visit(child)
			}
		}
	}
	visit(d)
	var added []uint64
	for inode, names := range met {
		file := t.links[inode]
		if !counted[inode] {
			m.size += file.size
			if names == file.names {
				m.exclusive += file.size
			}
			added = append(added, inode)
		}
		modified = max(modified, file.modified)
		m.shared = m.shared || names < file.names
	}
	if d.unreadable {
		m.state = inventory.ReadUnreadable
	}
	if modified > 0 {
		m.modified = time.Unix(0, modified)
	}
	return m, added
}

// ReadDir lists a folder in the home as it was read. It never says that a
// folder is missing when it only was not read.
func (t *tree) ReadDir(name string) ([]fs.DirEntry, error) {
	name = path.Clean(name)
	if !t.whole && !within(name, t.root) {
		return t.outside(name)
	}
	d := t.dirs[name]
	if d == nil {
		if !within(name, t.home) {
			return nil, errors.New("una cartella del repository è fuori dalla home")
		}
		for d == nil && name != path.Dir(name) {
			name = path.Dir(name)
			d = t.dirs[name]
		}
		if d != nil && !d.unreadable && !d.mount {
			return nil, fs.ErrNotExist
		}
	}
	if d == nil || d.unreadable || d.mount {
		return nil, errors.New("una cartella del repository non è leggibile")
	}
	if !within(name, t.home) {
		return nil, errors.New("una cartella del repository è fuori dalla home")
	}
	var entries []fs.DirEntry
	for _, child := range d.children {
		entries = append(entries, entry{path.Base(child.path), true})
	}
	for file := range d.files {
		entries = append(entries, entry{file, false})
	}
	return entries, nil
}

type entry struct {
	name string
	dir  bool
}

func (e entry) Name() string { return e.name }
func (e entry) IsDir() bool  { return e.dir }
func (e entry) Type() fs.FileMode {
	if e.dir {
		return fs.ModeDir
	}
	return 0
}
func (e entry) Info() (fs.FileInfo, error) { return nil, errors.ErrUnsupported }

// repositories returns the folders below d that are git repositories, also
// inside one another, without entering the folders in skip.
func repositories(d *dir, skip map[*dir]bool) []*dir {
	var found []*dir
	var visit func(*dir)
	visit = func(d *dir) {
		if skip[d] {
			return
		}
		has := func(name string) bool {
			return slices.ContainsFunc(d.children, func(c *dir) bool { return path.Base(c.path) == name })
		}
		bare := !d.git && d.head && has("objects") && has("refs")
		if d.git || bare {
			found = append(found, d)
		}
		if bare {
			return
		}
		for _, child := range d.children {
			if path.Base(child.path) != ".git" {
				visit(child)
			}
		}
	}
	visit(d)
	return found
}

// within reports whether name is folder or is inside it.
func within(name, folder string) bool {
	return name == folder || strings.HasPrefix(name, strings.TrimSuffix(folder, "/")+"/")
}

// parseMounts reads the folders to leave out from /proc/self/mountinfo, where
// spaces and line breaks are written as octal codes.
func parseMounts(mountinfo string) map[string]bool {
	device := ""
	mounts := map[string]bool{}
	for line := range strings.Lines(mountinfo) {
		fields := strings.Fields(line) // id, parent, device, folder shown, mount point.
		if len(fields) < 5 {
			continue
		}
		if fields[4] == "/" {
			device = fields[2]
		}
		// Snap mounts /snap on itself: it is still part of the distribution.
		if fields[2] == device && fields[3] == fields[4] {
			continue
		}
		mounts[strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(fields[4])] = true
	}
	return mounts
}
