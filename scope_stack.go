package textmate

import (
	"sync/atomic"
	"weak"
)

// ScopeStackID identifies one interned scope-name stack. IDs are comparable
// and unique within the current process, so they can be used directly as map
// keys. The zero value does not identify a scope stack.
//
// An ID remains valid for as long as the ScopeStack that returned it is
// reachable. IDs are runtime identities and must not be persisted.
type ScopeStackID struct {
	owner uint64
	index uint64
}

// IsZero reports whether id is the zero value.
func (id ScopeStackID) IsZero() bool {
	return id == ScopeStackID{}
}

// ScopeStack is an immutable, interned sequence of TextMate scope names.
// While equal scope sequences produced by one Grammar are both live, they have
// the same *ScopeStack and ScopeStackID, including when the tokenizer
// reconstructed its internal stack. A ScopeStack remains valid after its
// Grammar or Registry is no longer used.
//
// ScopeStack values are owned by the library and must not be modified. Its
// accessors are safe to call concurrently.
type ScopeStack struct {
	id   ScopeStackID
	path *scopeStack
	// names is only eagerly populated for shallow paths for internal
	// compatibility. Accessors read path so deep stacks stay lazy.
	names []string

	// category stores TokenCategory+1; zero means it has not been computed.
	category atomic.Uint32

	// compatibilityNames backs Token.Scopes when materialized. It is separate
	// from names so mutation through that legacy field cannot corrupt internals.
	compatibilityNames []string
}

// ID returns the stable runtime identity of s. A nil ScopeStack has the zero
// ID.
func (s *ScopeStack) ID() ScopeStackID {
	if s == nil {
		return ScopeStackID{}
	}
	return s.id
}

// Len returns the number of scope names in s.
func (s *ScopeStack) Len() int {
	if s == nil {
		return 0
	}
	if s.path != nil {
		return s.path.depth
	}
	return len(s.names)
}

// At returns the scope name at index and whether index is in range.
func (s *ScopeStack) At(index int) (string, bool) {
	if s == nil {
		return "", false
	}
	if s.path == nil {
		if index < 0 || index >= len(s.names) {
			return "", false
		}
		return s.names[index], true
	}
	if index < 0 || index >= s.path.depth {
		return "", false
	}
	node := s.path
	for skip := s.path.depth - 1 - index; skip > 0; skip-- {
		node = node.parent
	}
	return node.scopeName, true
}

// Names returns a fresh copy of the scope names, ordered outermost first.
func (s *ScopeStack) Names() []string {
	if s == nil {
		return nil
	}
	if s.path == nil {
		return append([]string(nil), s.names...)
	}
	return scopePathNames(s.path)
}

// Range calls yield for each scope name, ordered outermost first. Iteration
// stops when yield returns false.
func (s *ScopeStack) Range(yield func(string) bool) {
	if s == nil || yield == nil {
		return
	}
	if s.path == nil {
		for _, name := range s.names {
			if !yield(name) {
				return
			}
		}
		return
	}
	rangeScopePath(s.path, yield)
}

func rangeScopePath(path *scopeStack, yield func(string) bool) bool {
	if path == nil {
		return true
	}
	if path.parent != nil && !rangeScopePath(path.parent, yield) {
		return false
	}
	return yield(path.scopeName)
}

type scopeStackInterner struct {
	owner  uint64
	nextID uint64
	// byHash uses weak references so token scope stacks, their paths, and any
	// materialized legacy Scopes slices do not live as long as the Grammar.
	byHash    map[uint64][]weak.Pointer[ScopeStack]
	calls     uint64
	lastSweep uint64

	// recent is a small bounded identity cache for internal paths that survive
	// across adjacent tokens or lines (especially the root path). It avoids
	// hashing and comparing those common hits without retaining every transient
	// path created while matching captures.
	recent      [8]scopeStackCacheEntry
	recentIndex uint8
}

type scopeStackCacheEntry struct {
	stack weak.Pointer[ScopeStack]
}

var nextScopeStackOwner atomic.Uint64

const scopeStackInternerSweepInterval = 256

func (i *scopeStackInterner) intern(scopes *attributedScopeStack) *ScopeStack {
	var path *scopeStack
	if scopes != nil {
		path = scopes.scopePath
	}
	for index := range i.recent {
		stack := i.recent[index].stack.Value()
		if stack != nil && stack.path == path {
			return stack
		}
	}
	stack := i.internPathWithHash(path, hashScopePath(path))
	i.recent[i.recentIndex%uint8(len(i.recent))] = scopeStackCacheEntry{stack: weak.Make(stack)}
	i.recentIndex++
	return stack
}

const eagerScopeNameDepth = 32

// internPathWithHash takes an explicit hash so collision handling can be
// tested without depending on a naturally occurring 64-bit collision.
func (i *scopeStackInterner) internPathWithHash(path *scopeStack, hash uint64) *ScopeStack {
	if i.owner == 0 {
		i.owner = nextScopeStackOwner.Add(1)
	}
	if i.byHash == nil {
		i.byHash = make(map[uint64][]weak.Pointer[ScopeStack])
	}
	bucket := i.byHash[hash]
	live := bucket[:0]
	var canonical *ScopeStack
	for _, reference := range bucket {
		candidate := reference.Value()
		if candidate == nil {
			continue
		}
		live = append(live, reference)
		if canonical == nil && scopePathsEqual(path, candidate.path) {
			canonical = candidate
		}
	}
	if canonical != nil {
		i.storeBucket(hash, live, bucket)
		i.afterLookup()
		return canonical
	}

	depth := 0
	if path != nil {
		depth = path.depth
	}
	var names, compatibilityNames []string
	if depth <= eagerScopeNameDepth {
		names = scopePathNames(path)
		if depth > 0 {
			compatibilityNames = append([]string(nil), names...)
		}
	} else {
		names = nil
	}
	i.nextID++
	stack := &ScopeStack{
		id:                 ScopeStackID{owner: i.owner, index: i.nextID},
		path:               path,
		names:              names,
		compatibilityNames: compatibilityNames,
	}
	live = append(live, weak.Make(stack))
	i.storeBucket(hash, live, bucket)
	i.afterLookup()
	return stack
}

func (i *scopeStackInterner) storeBucket(
	hash uint64,
	live []weak.Pointer[ScopeStack],
	original []weak.Pointer[ScopeStack],
) {
	if len(live) == 0 {
		delete(i.byHash, hash)
		return
	}
	if len(live) < len(original) {
		clear(original[len(live):])
	}
	i.byHash[hash] = live
}

func (i *scopeStackInterner) afterLookup() {
	i.calls++
	interval := uint64(scopeStackInternerSweepInterval)
	if size := uint64(len(i.byHash)); size > interval {
		interval = size
	}
	if i.calls-i.lastSweep < interval {
		return
	}
	i.lastSweep = i.calls
	for hash, bucket := range i.byHash {
		live := bucket[:0]
		for _, reference := range bucket {
			if reference.Value() != nil {
				live = append(live, reference)
			}
		}
		i.storeBucket(hash, live, bucket)
	}
}

func (s *ScopeStack) materializeCompatibilityNames() []string {
	if s == nil {
		return nil
	}
	if s.compatibilityNames == nil {
		s.compatibilityNames = s.Names()
	}
	return s.compatibilityNames
}

func hashScopePath(path *scopeStack) uint64 {
	if path == nil {
		return hashOffset
	}
	return path.hash
}

func scopePathsEqual(a, b *scopeStack) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || a.depth != b.depth || a.hash != b.hash {
		return false
	}
	for a != nil && b != nil {
		if a.scopeName != b.scopeName {
			return false
		}
		a = a.parent
		b = b.parent
	}
	return a == nil && b == nil
}

func scopePathNames(path *scopeStack) []string {
	length := 0
	if path != nil {
		length = path.depth
	}
	names := make([]string, length)
	for item, index := path, length-1; item != nil; item, index = item.parent, index-1 {
		names[index] = item.scopeName
	}
	return names
}
