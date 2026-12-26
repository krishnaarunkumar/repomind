package gitread

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

const (
	maxPacks     = 1000
	maxIndex     = 1 << 30
	maxDeltas    = 4096 // The longest chain that Git itself writes is shorter.
	maxCacheSize = 96 << 20
)

// object returns an object by its ID, from a file of its own or from a pack.
func (r *Repo) object(id string) (object, error) {
	if !objectID.MatchString(id) {
		return object{}, ErrNotFound
	}
	if o, ok, err := r.loose(id); ok || err != nil {
		return o, err
	}
	raw, _ := hex.DecodeString(id)
	for _, p := range r.packs {
		if at, ok := p.find(raw); ok {
			return r.packed(p, at)
		}
	}
	return object{}, ErrNotFound
}

func (r *Repo) loose(id string) (object, bool, error) {
	f, err := r.common.Open("objects/" + id[:2] + "/" + id[2:])
	if err != nil {
		return object{}, false, nil
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return object{}, false, ErrDamaged
	}
	z, err := zlib.NewReader(bufio.NewReader(f))
	if err != nil {
		return object{}, false, ErrDamaged
	}
	in := bufio.NewReader(z)
	head, err := in.ReadString(0)
	kind, size, _ := strings.Cut(strings.TrimSuffix(head, "\x00"), " ")
	n, convErr := strconv.ParseInt(size, 10, 64)
	if err != nil || convErr != nil || n < 0 || n > maxObject {
		return object{}, false, ErrDamaged
	}
	data, err := exactly(in, n)
	return object{kind, data}, true, err
}

// exactly reads size bytes. It does not trust size enough to allocate it first.
func exactly(in io.Reader, size int64) ([]byte, error) {
	var out bytes.Buffer
	if n, err := io.Copy(&out, io.LimitReader(in, size+1)); err != nil || n != size {
		return nil, ErrDamaged
	}
	return out.Bytes(), nil
}

// pack is one file of objects with its sorted index.
type pack struct {
	data  *os.File
	size  int64
	index []byte
	count int
}

func (r *Repo) openPacks() error {
	dir, err := r.common.Open("objects/pack")
	if err != nil {
		return nil // All objects are in files of their own.
	}
	names, err := dir.Readdirnames(maxPacks * 4)
	_ = dir.Close()
	if err != nil && err != io.EOF {
		return ErrDamaged
	}
	sort.Strings(names)
	for _, name := range names {
		base, ok := strings.CutSuffix(name, ".idx")
		if !ok {
			continue
		}
		index, err := r.read(r.common, path.Join("objects/pack", name), maxIndex)
		if err != nil {
			return err
		}
		// Only version 2 is in use since 2007.
		if len(index) < 8+1024+40 || !bytes.Equal(index[:8], []byte{0xff, 't', 'O', 'c', 0, 0, 0, 2}) {
			return ErrUnsupported
		}
		p := &pack{index: index, count: int(binary.BigEndian.Uint32(index[8+255*4:]))}
		if p.count < 0 || int64(len(index)) < 8+1024+int64(p.count)*28+40 {
			return ErrDamaged
		}
		if p.data, err = r.common.Open(path.Join("objects/pack", base+".pack")); err != nil {
			continue
		}
		info, err := p.data.Stat()
		if err != nil || !info.Mode().IsRegular() {
			_ = p.data.Close()
			return ErrDamaged
		}
		p.size = info.Size()
		r.packs = append(r.packs, p)
	}
	return nil
}

func (p *pack) id(n int) []byte { return p.index[8+1024+n*20 : 8+1024+n*20+20] }

// first returns the position of the first ID that is not before prefix.
func (p *pack) first(prefix []byte) int {
	return sort.Search(p.count, func(n int) bool { return bytes.Compare(p.id(n), prefix) >= 0 })
}

func (p *pack) find(id []byte) (int64, bool) {
	n := p.first(id)
	if n >= p.count || !bytes.Equal(p.id(n), id) {
		return 0, false
	}
	offsets := 8 + 1024 + p.count*24
	at := binary.BigEndian.Uint32(p.index[offsets+n*4:])
	if at&(1<<31) == 0 {
		return int64(at), true
	}
	large := offsets + p.count*4 + int(at&^(1<<31))*8
	if large+8 > len(p.index)-40 {
		return 0, false
	}
	return int64(binary.BigEndian.Uint64(p.index[large:]) &^ (1 << 63)), true
}

// expand finds the only object whose ID starts with prefix.
func (r *Repo) expand(prefix string) (string, error) {
	found := make(map[string]bool)
	if dir, err := r.common.Open("objects/" + prefix[:2]); err == nil {
		names, _ := dir.Readdirnames(100_000)
		_ = dir.Close()
		for _, name := range names {
			if id := prefix[:2] + name; objectID.MatchString(id) && strings.HasPrefix(id, prefix) {
				found[id] = true
			}
		}
	}
	even := prefix[:len(prefix)/2*2]
	raw, _ := hex.DecodeString(even)
	for _, p := range r.packs {
		for n := p.first(raw); n < p.count; n++ {
			id := hex.EncodeToString(p.id(n))
			if !strings.HasPrefix(id, even) {
				break
			}
			if strings.HasPrefix(id, prefix) {
				found[id] = true
			}
		}
	}
	// Files and directories can share the start of a commit ID.
	only := ""
	for id := range found {
		if o, err := r.object(id); err == nil && (o.kind == "commit" || o.kind == "tag") {
			if only != "" {
				return "", ErrNotFound
			}
			only = id
		}
	}
	if only == "" {
		return "", ErrNotFound
	}
	return only, nil
}

var kinds = map[byte]string{1: "commit", 2: "tree", 3: "blob", 4: "tag"}

// packed reads an object at a position of a pack. Many are stored as the
// difference to another object, which can again be a difference.
func (r *Repo) packed(p *pack, at int64) (object, error) {
	var deltas [][]byte
	var base object
	for {
		if len(deltas) > maxDeltas {
			return object{}, ErrDamaged
		}
		key := strconv.Itoa(p.count) + p.data.Name() + ":" + strconv.FormatInt(at, 10)
		if o, ok := r.cache[key]; ok {
			base = o
			break
		}
		if at < 12 || at >= p.size {
			return object{}, ErrDamaged
		}
		in := bufio.NewReader(io.NewSectionReader(p.data, at, p.size-at))
		first, err := in.ReadByte()
		if err != nil {
			return object{}, ErrDamaged
		}
		kind, size := first>>4&7, int64(first&15)
		for shift, b := 4, first; b&0x80 != 0; shift += 7 {
			if b, err = in.ReadByte(); err != nil || shift > 32 {
				return object{}, ErrDamaged
			}
			size |= int64(b&0x7f) << shift
		}
		if size > maxObject {
			return object{}, ErrDamaged
		}
		next := int64(-1)
		var other string
		switch kind {
		case 6: // The base is earlier in this pack.
			b, err := in.ReadByte()
			back := int64(b & 0x7f)
			for n := 0; err == nil && b&0x80 != 0; n++ {
				if b, err = in.ReadByte(); n > 8 {
					return object{}, ErrDamaged
				}
				back = (back+1)<<7 | int64(b&0x7f)
			}
			if err != nil || back <= 0 || back >= at {
				return object{}, ErrDamaged
			}
			next = at - back
		case 7: // The base is named by its ID.
			var id [20]byte
			if _, err := io.ReadFull(in, id[:]); err != nil {
				return object{}, ErrDamaged
			}
			other = hex.EncodeToString(id[:])
		default:
			if kinds[kind] == "" {
				return object{}, ErrDamaged
			}
		}
		z, err := zlib.NewReader(in)
		if err != nil {
			return object{}, ErrDamaged
		}
		data, err := exactly(z, size)
		if err != nil {
			return object{}, err
		}
		if kind < 6 {
			base = object{kinds[kind], data}
			r.remember(key, base)
			break
		}
		deltas = append(deltas, data)
		if next >= 0 {
			at = next
			continue
		}
		if place, ok := p.find(mustHex(other)); ok {
			at = place
			continue
		}
		return object{}, ErrDamaged // Such packs exist only while they are sent.
	}
	for i := len(deltas) - 1; i >= 0; i-- {
		data, err := patch(base.data, deltas[i])
		if err != nil {
			return object{}, err
		}
		base = object{base.kind, data}
	}
	return base, nil
}

func mustHex(id string) []byte { raw, _ := hex.DecodeString(id); return raw }

func (r *Repo) remember(key string, o object) {
	if len(o.data) > 4<<20 {
		return
	}
	if r.cached += len(o.data); r.cached > maxCacheSize {
		clear(r.cache)
		r.cached = len(o.data)
	}
	r.cache[key] = o
}

// patch applies a delta: parts of the base, and new bytes.
func patch(base, delta []byte) ([]byte, error) {
	number := func() int64 {
		var n int64
		for shift := 0; len(delta) > 0 && shift < 63; shift += 7 {
			b := delta[0]
			delta = delta[1:]
			n |= int64(b&0x7f) << shift
			if b&0x80 == 0 {
				return n
			}
		}
		return -1
	}
	if from, size := number(), number(); from != int64(len(base)) || size < 0 || size > maxObject {
		return nil, ErrDamaged
	} else {
		var out []byte
		for len(delta) > 0 {
			op := delta[0]
			delta = delta[1:]
			if op&0x80 == 0 {
				if op == 0 || int(op) > len(delta) {
					return nil, ErrDamaged
				}
				out = append(out, delta[:op]...)
				delta = delta[op:]
			} else {
				var at, n int
				for bit := range 7 {
					if op&(1<<bit) == 0 {
						continue
					}
					if len(delta) == 0 {
						return nil, ErrDamaged
					}
					if bit < 4 {
						at |= int(delta[0]) << (8 * bit)
					} else {
						n |= int(delta[0]) << (8 * (bit - 4))
					}
					delta = delta[1:]
				}
				if n == 0 {
					n = 0x10000
				}
				if at+n > len(base) {
					return nil, ErrDamaged
				}
				out = append(out, base[at:at+n]...)
			}
			if int64(len(out)) > size {
				return nil, ErrDamaged
			}
		}
		if int64(len(out)) != size {
			return nil, ErrDamaged
		}
		return out, nil
	}
}
