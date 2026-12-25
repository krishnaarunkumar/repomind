package domain

import "time"

type Confidence string

const (
	ConfidenceConfirmed Confidence = "confirmed"
	ConfidenceUncertain Confidence = "uncertain"
)

type RelationKind string

const (
	RelationImports RelationKind = "imports"
	RelationCalls   RelationKind = "calls"
)

type SymbolKind string

const (
	KindFunction SymbolKind = "function"
	KindMethod   SymbolKind = "method"
	KindClass    SymbolKind = "class"
	KindType     SymbolKind = "type"
)

func (k SymbolKind) Valid() bool {
	switch k {
	case KindFunction, KindMethod, KindClass, KindType:
		return true
	default:
		return false
	}
}

type Repo struct {
	ID            int64      `json:"id"`
	Path          string     `json:"path"`
	Name          string     `json:"name"`
	IndexedCommit string     `json:"indexed_commit"`
	IndexedAt     *time.Time `json:"indexed_at,omitempty"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	Files         int        `json:"files"`
	Symbols       int        `json:"symbols"`
	Edges         int        `json:"edges"`
	Languages     []string   `json:"languages,omitempty"`
}

type FileMeta struct {
	ID          int64     `json:"id"`
	RepoID      int64     `json:"repo_id"`
	RelPath     string    `json:"rel_path"`
	Language    string    `json:"language"`
	ContentHash string    `json:"content_hash"`
	SizeBytes   int64     `json:"size_bytes"`
	ParseStatus string    `json:"parse_status"`
	LineCount   int       `json:"line_count"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Symbol struct {
	ID                  int64      `json:"id"`
	RepoID              int64      `json:"repo_id,omitempty"`
	FileID              int64      `json:"file_id,omitempty"`
	Kind                SymbolKind `json:"kind"`
	Name                string     `json:"name"`
	QualifiedName       string     `json:"qualified_name"`
	Ordinal             int        `json:"ordinal"`
	ParentQualifiedName string     `json:"parent_qualified_name,omitempty"`
	ParentSymbolID      *int64     `json:"parent_symbol_id,omitempty"`
	StartLine           int        `json:"start_line"`
	EndLine             int        `json:"end_line"`
	Signature           string     `json:"signature"`
	Doc                 string     `json:"doc,omitempty"`
	File                string     `json:"file,omitempty"`
	Language            string     `json:"language,omitempty"`
	// Bases and AssignedAttributes describe Python classes for the resolver.
	Bases              []string `json:"bases,omitempty"`
	AssignedAttributes []string `json:"assigned_attributes,omitempty"`
	// Rebound marks a declaration whose name is also bound to something else.
	Rebound bool `json:"rebound,omitempty"`
}

type ImportRecord struct {
	ID             int64  `json:"id,omitempty"`
	RepoID         int64  `json:"repo_id,omitempty"`
	FileID         int64  `json:"file_id,omitempty"`
	RawPath        string `json:"raw_path"`
	ImportedName   string `json:"imported_name,omitempty"`
	Alias          string `json:"alias,omitempty"`
	ResolvedFileID *int64 `json:"resolved_file_id,omitempty"`
	Line           int    `json:"line"`
}

type CallSite struct {
	ID                int64  `json:"id,omitempty"`
	RepoID            int64  `json:"repo_id,omitempty"`
	FileID            int64  `json:"file_id,omitempty"`
	File              string `json:"file,omitempty"`
	Language          string `json:"language,omitempty"`
	EnclosingSymbolID *int64 `json:"enclosing_symbol_id,omitempty"`
	EnclosingQN       string `json:"enclosing_qn,omitempty"`
	Callee            string `json:"callee"`
	Local             bool   `json:"local"`
	Line              int    `json:"line"`
	Col               int    `json:"col"`
	Hint              string `json:"hint,omitempty"`
	// Binding records what the called name is bound to at the call site. It is
	// the evidence a resolver needs before it may confirm an edge.
	Binding          CallBinding    `json:"binding,omitempty"`
	Resolution       CallResolution `json:"resolution,omitempty"`
	ResolutionReason string         `json:"resolution_reason,omitempty"`
}

type CallBinding string

const (
	BindingUnknown       CallBinding = ""
	BindingDirect        CallBinding = "direct"         // A declaration or import, named in Hint.
	BindingSelf          CallBinding = "self"           // The receiver is the enclosing method's own.
	BindingSuper         CallBinding = "super"          // Python super() in the class named in Hint.
	BindingInstance      CallBinding = "instance"       // A value constructed by the class named in Hint.
	BindingPackage       CallBinding = "package"        // A member of the Go package path in Hint.
	BindingTyped         CallBinding = "typed"          // Go type checking identified the method in Hint.
	BindingInterface     CallBinding = "interface"      // A Go interface method; the target is dynamic.
	BindingValue         CallBinding = "value"          // A receiver whose type is not known.
	BindingFunctionValue CallBinding = "function_value" // A variable or expression holding a function.
	BindingAmbiguous     CallBinding = "ambiguous"      // The name is bound more than once.
	BindingUnbound       CallBinding = "unbound"        // Not bound in the file.
	BindingBuiltin       CallBinding = "builtin"        // A predeclared Go identifier.
)

type CallResolution string

const (
	CallResolved   CallResolution = "resolved"
	CallUnresolved CallResolution = "unresolved"
	CallExternal   CallResolution = "external"
	CallBuiltin    CallResolution = "builtin"
)

// CallOutcome says what became of a call site. Every call site gets one, so a
// call that could not be linked stays visible.
type CallOutcome struct {
	Resolution CallResolution
	Reason     string
}

type ParseResult struct {
	Symbols []Symbol       `json:"symbols"`
	Imports []ImportRecord `json:"imports"`
	Calls   []CallSite     `json:"calls"`
}

type FileInput struct {
	RepoID     int64
	RelPath    string
	Language   string
	Content    []byte
	ModulePath string
}

type Edge struct {
	ID           int64        `json:"id"`
	RepoID       int64        `json:"repo_id,omitempty"`
	SrcSymbolID  *int64       `json:"src_symbol_id,omitempty"`
	SrcFileID    int64        `json:"src_file_id,omitempty"`
	DstSymbolID  *int64       `json:"dst_symbol_id,omitempty"`
	DstExternal  *string      `json:"dst_external,omitempty"`
	Kind         RelationKind `json:"kind"`
	Confidence   Confidence   `json:"confidence"`
	Reason       string       `json:"reason"`
	FileID       int64        `json:"file_id,omitempty"`
	Line         int          `json:"line"`
	Col          int          `json:"col"`
	SrcQN        string       `json:"src_qn,omitempty"`
	DstQN        string       `json:"dst_qn,omitempty"`
	SrcFile      string       `json:"src_file,omitempty"`
	DstFile      string       `json:"dst_file,omitempty"`
	SrcLine      int          `json:"src_line,omitempty"`
	DstLine      int          `json:"dst_line,omitempty"`
	SrcStartLine int          `json:"src_start_line,omitempty"`
	DstStartLine int          `json:"dst_start_line,omitempty"`
}

type Resolution struct {
	Edges           []Edge
	ImportFiles     map[int64]int64
	Calls           map[int64]CallOutcome
	UnresolvedCalls int
	ExternalCalls   int
	TotalCalls      int
}

type IndexMode string

const (
	IndexFull        IndexMode = "full"
	IndexIncremental IndexMode = "incremental"
)

type IndexJob struct {
	ID           int64      `json:"id"`
	RepoID       int64      `json:"repo_id"`
	Mode         IndexMode  `json:"mode"`
	Status       string     `json:"status"`
	Phase        string     `json:"phase"`
	FilesTotal   int        `json:"files_total"`
	FilesDone    int        `json:"files_done"`
	ChangedFiles int        `json:"changed_files"`
	Error        string     `json:"error,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

type IndexSummary struct {
	RepoID          int64     `json:"repo_id"`
	JobID           int64     `json:"job_id"`
	Mode            IndexMode `json:"mode"`
	Commit          string    `json:"commit"`
	FilesTotal      int       `json:"files_total"`
	FilesChanged    int       `json:"files_changed"`
	FilesSkipped    int       `json:"files_skipped"`
	FilesRemoved    int       `json:"files_removed"`
	FilesFailed     int       `json:"files_failed"`
	Symbols         int       `json:"symbols"`
	Edges           int       `json:"edges"`
	ConfirmedEdges  int       `json:"confirmed_edges"`
	UncertainEdges  int       `json:"uncertain_edges"`
	UnresolvedCalls int       `json:"unresolved_calls"`
	ExternalCalls   int       `json:"external_calls"`
	DurationMS      int64     `json:"duration_ms"`
}

type RelatedSymbol struct {
	Symbol     Symbol     `json:"symbol"`
	Confidence Confidence `json:"confidence"`
	Reason     string     `json:"reason"`
	File       string     `json:"file"`
	Line       int        `json:"line"`
	CallFile   string     `json:"call_file,omitempty"`
	CallLine   int        `json:"call_line,omitempty"`
}

type SymbolDetail struct {
	Symbol  Symbol          `json:"symbol"`
	Callers []RelatedSymbol `json:"callers"`
	Callees []RelatedSymbol `json:"callees"`
	Imports []ImportRecord  `json:"imports"`
}

type ImpactPathNode struct {
	SymbolID      int64  `json:"symbol_id"`
	QualifiedName string `json:"qualified_name"`
	File          string `json:"file"`
	Line          int    `json:"line"`
}

type ImpactItem struct {
	Symbol     Symbol           `json:"symbol"`
	File       string           `json:"file"`
	Line       int              `json:"line"`
	Distance   int              `json:"distance"`
	Path       []ImpactPathNode `json:"path"`
	Confidence Confidence       `json:"confidence"`
	Reason     string           `json:"reason,omitempty"`
}

// ImpactOutcome summarises a report. An empty result is ImpactNoneFound, never
// a claim that a change is safe.
type ImpactOutcome string

const (
	ImpactFound     ImpactOutcome = "found"
	ImpactPossible  ImpactOutcome = "possible"
	ImpactNoneFound ImpactOutcome = "none_found"
)

// ImpactCallSite is a call relevant to a report that is not a link between two
// known symbols. Caller is nil for code at file scope.
type ImpactCallSite struct {
	File       string          `json:"file"`
	Line       int             `json:"line"`
	Col        int             `json:"col"`
	Callee     string          `json:"callee"`
	Caller     *ImpactPathNode `json:"caller,omitempty"`
	MayCall    *ImpactPathNode `json:"may_call,omitempty"`
	Confidence Confidence      `json:"confidence,omitempty"`
	Reason     string          `json:"reason"`
}

type ImpactReport struct {
	Target         ImpactPathNode `json:"target"`
	Direction      string         `json:"direction"`
	MaxDepth       int            `json:"max_depth"`
	Direct         []ImpactItem   `json:"direct"`
	Transitive     []ImpactItem   `json:"transitive"`
	UncertainPaths []ImpactItem   `json:"uncertain_paths"`
	Truncated      bool           `json:"truncated"`
	ScannedNodes   int            `json:"scanned_nodes"`
	Outcome        ImpactOutcome  `json:"outcome"`
	// FileScopeCallers run when a file is loaded and have no enclosing symbol.
	FileScopeCallers []ImpactCallSite `json:"file_scope_callers"`
	// UnresolvedCalls share a name with the target or a confirmed result
	// (downstream), or are made by one of them (upstream).
	UnresolvedCalls []ImpactCallSite `json:"unresolved_calls"`
	UnresolvedTotal int              `json:"unresolved_total"`
	Limitations     []string         `json:"limitations"`
}

type SearchResult struct {
	Symbol      Symbol  `json:"symbol"`
	Score       float64 `json:"score"`
	MatchReason string  `json:"match_reason"`
	Snippet     string  `json:"snippet"`
}

type GraphNode struct {
	ID            string     `json:"id"`
	Label         string     `json:"label"`
	Kind          SymbolKind `json:"kind"`
	QualifiedName string     `json:"qualified_name"`
	File          string     `json:"file"`
	Line          int        `json:"line"`
	Language      string     `json:"language"`
	InDegree      int        `json:"in_degree"`
	OutDegree     int        `json:"out_degree"`
}

type GraphEdge struct {
	ID         string       `json:"id"`
	Source     string       `json:"source"`
	Target     string       `json:"target"`
	Kind       RelationKind `json:"kind"`
	Confidence Confidence   `json:"confidence"`
	Reason     string       `json:"reason"`
	File       string       `json:"file"`
	Line       int          `json:"line"`
}

type GraphData struct {
	Nodes     []GraphNode `json:"nodes"`
	Edges     []GraphEdge `json:"edges"`
	Root      string      `json:"root,omitempty"`
	Truncated bool        `json:"truncated"`
}

type SymbolPage struct {
	Symbols    []Symbol `json:"symbols"`
	NextCursor string   `json:"next_cursor,omitempty"`
	Total      int      `json:"total"`
}

type JobAccepted struct {
	JobID int64 `json:"job_id"`
}
