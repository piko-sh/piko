---
title: Safedisk API
description: Sandbox factory and sandboxed filesystem operations for path-validated I/O.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 280
---

# Safedisk API

Use `piko.sh/safedisk` to confine file operations to a directory. A factory checks the requested root against its allowed paths. An `os.Root` sandbox rejects paths and symlinks that lead outside that root.

## Factory

A `Factory` creates sandboxes and checks paths against its allow-list through the following interface:

```go
type Factory interface {
    Create(purpose, path string, mode Mode) (Sandbox, error)
    MustCreate(purpose, path string, mode Mode) Sandbox
    IsPathAllowed(path string) bool
    AllowedPaths() []string
}
```

| Method | Purpose |
|---|---|
| `Create(purpose, path, mode)` | Create a sandbox at `path`. Returns an error wrapping `ErrPathNotAllowed` if `path` is not the working directory, an allowed path or a directory beneath one of them. `purpose` is descriptive text used in error messages and logs. |
| `MustCreate(purpose, path, mode)` | Same as `Create` but panics on error. |
| `IsPathAllowed(path)` | Reports whether `Create` would accept a path without creating a sandbox. |
| `AllowedPaths()` | Returns the allow-list, which always holds the working directory first, followed by the configured paths. It is never empty. |

### Constructors

The package builds factories and standalone sandboxes through the following functions:

```go
func NewFactory(config FactoryConfig) (Factory, error)
func NewCLIFactory(cwd string) (Factory, error)
func NewSandbox(directory string, mode Mode) (Sandbox, error)
func NewSandboxWithOptions(directory string, mode Mode, options ...Option) (Sandbox, error)
func NewNoOpSandbox(directory string, mode Mode) (Sandbox, error)
func NewNoOpSandboxWithOptions(directory string, mode Mode, options ...Option) (Sandbox, error)
```

| Function | Purpose |
|---|---|
| `NewFactory(config)` | Build a factory from `FactoryConfig`. |
| `NewCLIFactory(cwd)` | Build a factory for CLI tools. It enables `os.Root` sandboxing and allows only the working directory and the directories beneath it. An empty `cwd` detects the working directory. |
| `NewSandbox(directory, mode)` | Create an `os.Root` sandbox directly, without a factory. A read-only sandbox needs an existing directory, and a read-write sandbox creates the directory when it is missing. |
| `NewSandboxWithOptions(directory, mode, options...)` | Same as `NewSandbox`, with extra checks from the options below. |
| `NewNoOpSandbox(directory, mode)` | Create a sandbox that confines paths only lexically, with no `os.Root` isolation. |
| `NewNoOpSandboxWithOptions(directory, mode, options...)` | Same as `NewNoOpSandbox`, with extra checks from the options below. |

Two options add checks to a sandbox, and sub-sandboxes opened with `OpenRoot` inherit them:

| Option | Effect |
|---|---|
| `WithRequireSingleLink()` | Refuse to open a file with more than one hard link, returning `ErrMultipleLinks`. |
| `WithNoSymlinks()` | Refuse to follow or create symbolic links, including links that stay inside the sandbox, returning `ErrSymlinkNotAllowed`. |

### `FactoryConfig`

`FactoryConfig` holds the settings that `NewFactory` reads:

```go
type FactoryConfig struct {
    CWD               string   // Current working directory, always allowed. Detected when empty.
    AllowedPaths      []string // Extra roots that may be sandboxed. The working directory is always allowed, so an empty list allows only it.
    Enabled           bool     // false creates no-op sandboxes (no real isolation, useful for tests).
    RequireSingleLink bool     // Refuse files with more than one hard link.
    NoSymlinks        bool     // Refuse to follow or create symbolic links.
}
```

No setting allows every path.

## Modes

A sandbox's mode decides whether it accepts writes:

```go
type Mode uint8

const (
    ModeReadOnly Mode = iota
    ModeReadWrite
)
```

`Mode.String()` returns the human-readable form, and a sandbox reports its mode through `Mode()` and `IsReadOnly()`.

## Sandbox interface

`Sandbox` exposes a confined version of the familiar `os` file functions. The sandbox root resolves every relative path, and the kernel rejects absolute paths and paths that escape with `..`. The tables below group the methods by purpose.

### Read

| Method | Purpose |
|---|---|
| `Open(name) (FileHandle, error)` | Open a file for reading. |
| `ReadFile(name) ([]byte, error)` | Read the entire file. |
| `ReadFileLimit(name, maxBytes) ([]byte, int64, error)` | Stat-then-read with a size cap. Returns `(data, statSize, error)`. Refuses to allocate when the file exceeds `maxBytes`, returning `ErrFileExceedsLimit`, so a malformed or attacker-influenced file cannot dominate memory. |
| `Stat(name) (fs.FileInfo, error)` | Follows symlinks. |
| `Lstat(name) (fs.FileInfo, error)` | Does not follow symlinks. |
| `ReadDir(name) ([]fs.DirEntry, error)` | Directory entries. |
| `WalkDir(root, walkFunc) error` | Recursive walk under `root`. |
| `Readlink(name) (string, error)` | Return the target of a symbolic link as stored. |
| `FS() fs.FS` | Return a read-only `fs.FS` view confined to the sandbox. It also implements `fs.StatFS`, `fs.ReadFileFS`, `fs.ReadDirFS` and `fs.ReadLinkFS`. |

### Write

The following methods change files and directories. Each one returns an error wrapping `ErrReadOnly` when the sandbox is read-only.

| Method | Purpose |
|---|---|
| `Create(name) (FileHandle, error)` | Create or truncate a file for writing. |
| `OpenFile(name, flag, perm) (FileHandle, error)` | Most flexible open (mirrors `os.OpenFile`). |
| `WriteFile(name, data, perm) error` | Create or truncate, write, close. |
| `WriteFileAtomic(name, data, perm) error` | Writes to a temporary file in the same directory and then renames it, so a crash mid-write leaves the old file intact. |
| `Mkdir(name, perm) error` | Create one directory. |
| `MkdirAll(path, perm) error` | Create the full path tree. |
| `Remove(name) error` | Delete a file or empty directory. |
| `RemoveAll(path) error` | Delete recursively. |
| `Rename(oldpath, newpath) error` | Both paths must be inside the same sandbox. |
| `Chmod(name, mode) error` | Change permissions. |
| `Chtimes(name, atime, mtime) error` | Change the access and modification times. |
| `Chown(name, uid, gid) error` | Change the numeric owner and group, following a symbolic link in the final component. |
| `Lchown(name, uid, gid) error` | Change the numeric owner and group without following a symbolic link in the final component. |
| `Symlink(oldname, newname) error` | Create `newname` as a symbolic link to `oldname`. |
| `Link(oldname, newname) error` | Create `newname` as a hard link to `oldname` inside the sandbox. |
| `CreateTemp(dir, pattern) (FileHandle, error)` | Like `os.CreateTemp` but inside the sandbox. |
| `MkdirTemp(dir, pattern) (string, error)` | Like `os.MkdirTemp` but inside the sandbox. |

### Inspect

| Method | Purpose |
|---|---|
| `Root() string` | Absolute path of the sandbox root. |
| `Mode() Mode` | The configured `Mode`. |
| `IsReadOnly() bool` | Reports whether the sandbox refuses writes. |
| `IsNoOp() bool` | Reports whether the sandbox confines paths only lexically, without `os.Root`. |
| `OpenRoot(directory, mode) (Sandbox, error)` | Open an existing directory inside the sandbox as a sub-sandbox. A read-write sub-sandbox of a read-only parent fails with `ErrReadOnly`. |
| `Close() error` | Release the underlying `os.Root` handle. |
| `RelPath(path) string` | Convert an absolute path (or one prefixed with the sandbox folder name) to a sandbox-relative path. |

## `FileHandle`

A `FileHandle` exposes the standard `io.Reader`, `io.Writer` and `io.Closer` methods, plus stat, sync, truncate and seek. The concrete implementation is `*File`, which `Open`, `Create`, `OpenFile` and `CreateTemp` return. The following table lists its methods:

| Method | Purpose |
|---|---|
| `Name() string` | Sandbox-relative name. |
| `AbsolutePath() string` | Absolute path on disk. |
| `Read`, `ReadAt`, `Write`, `WriteAt`, `WriteString`, `Seek` | Standard byte-level operations. |
| `Sync() error` | Flush to disk. |
| `Truncate(size) error` | Truncate to length. |
| `Stat() (fs.FileInfo, error)` | File info. |
| `Chmod(mode) error` | Change permissions. |
| `ReadDir(n) ([]fs.DirEntry, error)` | Directory entries (when the handle is a directory). |
| `Fd() uintptr` | Underlying file descriptor. |
| `Close() error` | Release the handle. |

## Errors

The package exports sentinel errors for the common rejection cases, which callers match with `errors.Is`:

| Error | Returned when |
|---|---|
| `ErrReadOnly` | A write reaches a read-only sandbox, or `OpenRoot` would widen the parent's mode. Also matches `fs.ErrPermission`. |
| `ErrClosed` | An operation reaches a closed sandbox. Also matches `fs.ErrClosed`. |
| `ErrPathNotAllowed` | A factory is asked for a sandbox outside its allowed paths. Also matches `fs.ErrPermission`. |
| `ErrMultipleLinks` | A sandbox with `WithRequireSingleLink` meets a file with more than one hard link. Also matches `fs.ErrPermission`. |
| `ErrSymlinkNotAllowed` | A sandbox with `WithNoSymlinks` is asked to follow or create a symbolic link. Also matches `fs.ErrPermission`. |
| `ErrFileExceedsLimit` | `ReadFileLimit` finds a file larger than its cap. |
| `ErrInvalidLimit` | `ReadFileLimit` receives a cap that is not positive. |

Two helpers classify path errors. `IsEscape(err)` reports whether a path was refused because it would leave the sandbox, and `IsNotExist(err)` reports whether a file or directory does not exist.

## Mock

`safedisk` ships in-memory mocks for tests that should not touch disk. `NewMockSandbox(root, mode)` returns a `*MockSandbox`, which implements `Sandbox`, and `NewMockFileHandle(name, absolutePath, initialData)` returns a `*MockFileHandle`, which implements `FileHandle`.

## See also

- Source: [`piko.sh/safedisk`](https://github.com/piko-sh/safedisk), a standalone module that Piko depends on.
- [About swappable providers](../explanation/about-the-hexagonal-architecture.md) for why Piko routes file access through an interface.
