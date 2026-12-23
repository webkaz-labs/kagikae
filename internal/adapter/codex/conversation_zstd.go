package codex

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"io"
)

// decompressConversation reads a file that Codex compressed with zstd. The standard
// library has a decoder but exports none: debug/elf uses it for a compressed section.
// So the file gets the headers of an ELF object in front whose only section it is.
// Replace this when compress/zstd or a dependency is there.
func decompressConversation(file io.ReaderAt, size int64) (io.Reader, error) {
	const (
		fileHeader    = 64 // elf.Header64
		sectionHeader = 64 // elf.Section64
		compression   = 24 // elf.Chdr64
		content       = fileHeader + 2*sectionHeader
	)
	header := elf.Header64{
		Type: uint16(elf.ET_REL), Machine: uint16(elf.EM_X86_64), Version: uint32(elf.EV_CURRENT),
		Shoff: fileHeader, Ehsize: fileHeader, Shentsize: sectionHeader, Shnum: 2,
	}
	copy(header.Ident[:], elf.ELFMAG)
	header.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	header.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	header.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)
	var head bytes.Buffer
	for _, part := range []any{
		header,
		elf.Section64{},
		elf.Section64{
			Type: uint32(elf.SHT_PROGBITS), Flags: uint64(elf.SHF_COMPRESSED), Off: content, Size: uint64(compression + size),
		},
		// The size is only for seeking, which nothing here does.
		elf.Chdr64{Type: uint32(elf.COMPRESS_ZSTD)},
	} {
		if err := binary.Write(&head, binary.LittleEndian, part); err != nil {
			return nil, err
		}
	}
	object, err := elf.NewFile(prefixedFile{head.Bytes(), file})
	if err != nil {
		return nil, err
	}
	return object.Sections[1].Open(), nil
}

// prefixedFile is file with prefix in front.
type prefixedFile struct {
	prefix []byte
	file   io.ReaderAt
}

func (p prefixedFile) ReadAt(b []byte, off int64) (int, error) {
	n := 0
	if off < int64(len(p.prefix)) {
		if n = copy(b, p.prefix[off:]); n == len(b) {
			return n, nil
		}
	}
	m, err := p.file.ReadAt(b[n:], off+int64(n)-int64(len(p.prefix)))
	return n + m, err
}
