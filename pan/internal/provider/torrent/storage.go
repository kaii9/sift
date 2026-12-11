package torrent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/segments"
	"github.com/anacrolix/torrent/storage"
)

// classicFileStorage 是基于标准文件读写（每次读写后立即关闭句柄）的 BT 存储实现。
//
// anacrolix/torrent v1.61 默认的 storage.NewFileOpts 使用 mmapFileIo，它在 fileTorrentImpl.Close()
// 里不会释放缓存的 mmap 与文件句柄，还会把完成的文件 chmod 为 0444（只读）。在 Windows 上会导致：
//  1. 暂停续传或下完后 os.Rename / os.Remove 报 "being used by another process" 或 "Access is denied"；
//  2. 未勾选文件的边界 .part 文件无法清理，留下空目录；
//  3. 下载完的文件带只读属性，用户删除文件或测试清理 TempDir 时报 Access is denied。
//
// 这里采用每次操作后立即关闭 *os.File + 单文件 RWMutex + Close 标记的方式，
// 保证在 rename 和 Drop/Close 之后绝不遗留任何打开句柄，且文件权限保持可写（0644）。
type classicFileStorage struct {
	baseDir      string
	pathMaker    func(info *metainfo.Info, fileIndex int, fi metainfo.FileInfo) string
	usePartFiles bool
	pc           storage.PieceCompletion
}

func newClassicFileStorage(
	baseDir string,
	pathMaker func(info *metainfo.Info, fileIndex int, fi metainfo.FileInfo) string,
	usePartFiles bool,
) storage.ClientImplCloser {
	if pathMaker == nil {
		pathMaker = defaultClassicPathMaker
	}
	return &classicFileStorage{
		baseDir:      baseDir,
		pathMaker:    pathMaker,
		usePartFiles: usePartFiles,
		pc:           storage.NewMapPieceCompletion(),
	}
}

func defaultClassicPathMaker(info *metainfo.Info, _ int, fi metainfo.FileInfo) string {
	var parts []string
	if info.BestName() != metainfo.NoName {
		parts = append(parts, info.BestName())
	}
	parts = append(parts, fi.BestPath()...)
	return filepath.Join(parts...)
}

func (c *classicFileStorage) Close() error {
	return c.pc.Close()
}

func (c *classicFileStorage) OpenTorrent(
	_ context.Context,
	info *metainfo.Info,
	infoHash metainfo.Hash,
) (storage.TorrentImpl, error) {
	baseAbs, err := filepath.Abs(c.baseDir)
	if err != nil {
		return storage.TorrentImpl{}, err
	}
	upverted := info.UpvertedFiles()
	files := make([]*classicFile, len(upverted))
	for i, fi := range upverted {
		rel := c.pathMaker(info, i, fi)
		finalPath := filepath.Join(baseAbs, rel)
		if !isSubPath(baseAbs, finalPath) {
			return storage.TorrentImpl{}, fmt.Errorf("file %d: path %q escapes %q", i, finalPath, baseAbs)
		}
		if fi.Length == 0 {
			if err := createZeroLengthFile(finalPath); err != nil {
				return storage.TorrentImpl{}, fmt.Errorf("creating zero length file: %w", err)
			}
		}
		files[i] = &classicFile{
			finalPath:  finalPath,
			partPath:   finalPath + ".part",
			length:     fi.Length,
			offset:     fi.TorrentOffset,
			beginPiece: fi.BeginPieceIndex(info.PieceLength),
			endPiece:   fi.EndPieceIndex(info.PieceLength),
		}
	}

	t := &classicTorrent{
		info:           info,
		infoHash:       infoHash,
		files:          files,
		segmentLocater: info.FileSegmentsIndex(),
		usePartFiles:   c.usePartFiles,
		pc:             c.pc,
	}
	if t.usePartFiles {
		if err := t.inferCompletionFromDisk(); err != nil {
			return storage.TorrentImpl{}, err
		}
	}
	return storage.TorrentImpl{
		Piece: t.piece,
		Close: t.close,
	}, nil
}

func isSubPath(baseAbs, target string) bool {
	rel, err := filepath.Rel(baseAbs, target)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

func createZeroLengthFile(name string) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		if st, statErr := os.Stat(name); statErr == nil && st.Mode().IsRegular() && st.Size() == 0 {
			return nil
		}
		return err
	}
	return f.Close()
}

type classicFile struct {
	mu         sync.RWMutex
	closed     bool
	finalPath  string
	partPath   string
	length     int64
	offset     int64
	beginPiece int
	endPiece   int
}

type classicTorrent struct {
	info           *metainfo.Info
	infoHash       metainfo.Hash
	files          []*classicFile
	segmentLocater segments.Index
	usePartFiles   bool
	pc             storage.PieceCompletion
}

func (t *classicTorrent) inferCompletionFromDisk() error {
	notComplete := make([]bool, t.info.NumPieces())
	for _, f := range t.files {
		st, err := os.Stat(f.finalPath)
		if err == nil && st.Size() == f.length {
			continue
		}
		for p := f.beginPiece; p < f.endPiece; p++ {
			notComplete[p] = true
		}
	}
	for p, nc := range notComplete {
		key := metainfo.PieceKey{InfoHash: t.infoHash, Index: p}
		if nc {
			if c, err := t.pc.Get(key); err == nil && c.Complete {
				if err := t.pc.Set(key, false); err != nil {
					return err
				}
			}
		} else {
			if err := t.pc.Set(key, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *classicTorrent) close() error {
	// 对每个文件依次加写锁并置 closed=true，等待所有正在进行的读写完成并关闭文件句柄。
	for _, f := range t.files {
		f.mu.Lock()
		f.closed = true
		f.mu.Unlock()
	}
	return nil
}

func (t *classicTorrent) piece(p metainfo.Piece) storage.PieceImpl {
	return &classicPiece{t: t, p: p}
}

func (t *classicTorrent) openReadLocked(f *classicFile) (*os.File, error) {
	if f.closed {
		return nil, fs.ErrClosed
	}
	if t.usePartFiles {
		fh, err := os.Open(f.partPath)
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			return fh, err
		}
	}
	return os.Open(f.finalPath)
}

func (t *classicTorrent) readFileAt(f *classicFile, b []byte, off int64) (int, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	fh, err := t.openReadLocked(f)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, io.EOF
	}
	if err != nil {
		return 0, err
	}
	defer fh.Close()

	if int64(len(b)) > f.length-off {
		b = b[:f.length-off]
	}
	var n int
	for off < f.length && len(b) > 0 {
		n1, err1 := fh.ReadAt(b, off)
		b = b[n1:]
		n += n1
		off += int64(n1)
		if n1 == 0 {
			err = err1
			break
		}
	}
	return n, err
}

func (t *classicTorrent) writeFileAt(f *classicFile, p []byte, off int64) (int, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		return 0, fs.ErrClosed
	}
	target := f.finalPath
	if t.usePartFiles {
		target = f.partPath
		// 如果目标正式文件已经存在且没有 .part 文件（例如多文件种子跨文件边界块写到已完成的相邻文件），
		// 直接写入正式文件，避免生成仅含边界块的残缺 .part 文件随后覆盖完整文件。
		if _, err := os.Stat(f.partPath); errors.Is(err, fs.ErrNotExist) {
			if _, err2 := os.Stat(f.finalPath); err2 == nil {
				target = f.finalPath
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, err
	}
	fh, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := fh.WriteAt(p, off)
	closeErr := fh.Close()
	if err == nil {
		err = closeErr
	}
	return n, err
}

func (t *classicTorrent) writeFileTo(w io.Writer, f *classicFile, ext segments.Extent) (int64, error) {
	if ext.Length == 0 {
		return 0, nil
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	fh, err := t.openReadLocked(f)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	defer fh.Close()

	sr := io.NewSectionReader(fh, ext.Start, ext.Length)
	n, err := io.CopyN(w, sr, ext.Length)
	if errors.Is(err, io.EOF) {
		return n, nil
	}
	return n, err
}

func (t *classicTorrent) promotePartFile(f *classicFile) error {
	if !t.usePartFiles {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	err := os.Rename(f.partPath, f.finalPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (t *classicTorrent) demotePartFile(f *classicFile) error {
	if !t.usePartFiles {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	err := os.Rename(f.finalPath, f.partPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

type classicPiece struct {
	t *classicTorrent
	p metainfo.Piece
}

var _ interface {
	storage.PieceImpl
	io.WriterTo
} = (*classicPiece)(nil)

func (cp *classicPiece) pieceKey() metainfo.PieceKey {
	return metainfo.PieceKey{InfoHash: cp.t.infoHash, Index: cp.p.Index()}
}

func (cp *classicPiece) extent() segments.Extent {
	return segments.Extent{Start: cp.p.Offset(), Length: cp.p.Length()}
}

func (cp *classicPiece) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, os.ErrInvalid
	}
	if off >= cp.p.Length() {
		return 0, io.EOF
	}
	if int64(len(b)) > cp.p.Length()-off {
		b = b[:cp.p.Length()-off]
	}
	var n int
	for fileIndex, ext := range cp.t.segmentLocater.LocateIter(segments.Extent{
		Start:  cp.p.Offset() + off,
		Length: int64(len(b)),
	}) {
		n1, err1 := cp.t.readFileAt(cp.t.files[fileIndex], b[:ext.Length], ext.Start)
		n += n1
		b = b[n1:]
		if int64(n1) == ext.Length {
			if err1 != nil && !errors.Is(err1, io.EOF) {
				return n, err1
			}
			continue
		}
		if err1 == nil {
			err1 = io.EOF
		}
		return n, err1
	}
	if len(b) > 0 {
		return n, io.EOF
	}
	return n, nil
}

func (cp *classicPiece) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > cp.p.Length() {
		return 0, os.ErrInvalid
	}
	var n int
	for fileIndex, ext := range cp.t.segmentLocater.LocateIter(segments.Extent{
		Start:  cp.p.Offset() + off,
		Length: int64(len(p)),
	}) {
		n1, err1 := cp.t.writeFileAt(cp.t.files[fileIndex], p[:ext.Length], ext.Start)
		n += n1
		p = p[n1:]
		if err1 == nil && int64(n1) != ext.Length {
			err1 = io.ErrShortWrite
		}
		if err1 != nil {
			return n, err1
		}
	}
	return n, nil
}

func (cp *classicPiece) WriteTo(w io.Writer) (int64, error) {
	var total int64
	for fileIndex, ext := range cp.t.segmentLocater.LocateIter(cp.extent()) {
		n1, err := cp.t.writeFileTo(w, cp.t.files[fileIndex], ext)
		total += n1
		if err != nil || n1 < ext.Length {
			return total, err
		}
	}
	return total, nil
}

func (cp *classicPiece) Completion() storage.Completion {
	c, err := cp.t.pc.Get(cp.pieceKey())
	if err != nil {
		c.Err = err
		return c
	}
	if !c.Ok || !c.Complete {
		return c
	}
	for fileIndex, ext := range cp.t.segmentLocater.LocateIter(cp.extent()) {
		f := cp.t.files[fileIndex]
		f.mu.RLock()
		st, statErr := os.Stat(f.finalPath)
		if cp.t.usePartFiles && errors.Is(statErr, fs.ErrNotExist) {
			st, statErr = os.Stat(f.partPath)
		}
		f.mu.RUnlock()
		if statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				cp.markFileIncompleteFrom(f, 0)
				c.Complete = false
				return c
			}
			c.Err = statErr
			c.Complete = false
			return c
		}
		if st.Size() < ext.End() {
			cp.markFileIncompleteFrom(f, st.Size())
			c.Complete = false
			return c
		}
	}
	return c
}

func (cp *classicPiece) markFileIncompleteFrom(f *classicFile, size int64) {
	if size >= f.length {
		return
	}
	pl := cp.t.info.PieceLength
	begin := int((f.offset + size) / pl)
	end := int((f.offset + f.length + pl - 1) / pl)
	for p := begin; p < end; p++ {
		_ = cp.t.pc.Set(metainfo.PieceKey{InfoHash: cp.t.infoHash, Index: p}, false)
	}
}

func (cp *classicPiece) MarkComplete() error {
	if err := cp.t.pc.Set(cp.pieceKey(), true); err != nil {
		return err
	}
	if !cp.t.usePartFiles {
		return nil
	}
	for fileIndex := range cp.t.segmentLocater.LocateIter(cp.extent()) {
		f := cp.t.files[fileIndex]
		complete, err := cp.allFilePiecesComplete(f)
		if err != nil {
			return err
		}
		if !complete {
			continue
		}
		if err := cp.t.promotePartFile(f); err != nil {
			return fmt.Errorf("promoting part file %q: %w", f.finalPath, err)
		}
	}
	return nil
}

func (cp *classicPiece) allFilePiecesComplete(f *classicFile) (bool, error) {
	for p := f.beginPiece; p < f.endPiece; p++ {
		c, err := cp.t.pc.Get(metainfo.PieceKey{InfoHash: cp.t.infoHash, Index: p})
		if err != nil {
			return false, err
		}
		if !c.Ok || !c.Complete {
			return false, nil
		}
	}
	return true, nil
}

func (cp *classicPiece) MarkNotComplete() error {
	if err := cp.t.pc.Set(cp.pieceKey(), false); err != nil {
		return err
	}
	if !cp.t.usePartFiles {
		return nil
	}
	for fileIndex := range cp.t.segmentLocater.LocateIter(cp.extent()) {
		if err := cp.t.demotePartFile(cp.t.files[fileIndex]); err != nil {
			return fmt.Errorf("restoring part file: %w", err)
		}
	}
	return nil
}
