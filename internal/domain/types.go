package domain

import "time"

type Confidence string

const (
	ConfidenceConfirmed Confidence = "confirmed"
	ConfidenceProbable  Confidence = "probable"
)

type RelationKind string

// Relation kinds are never interchangeable. Analyzers currently produce imports
// and calls; the language support matrix records who produces the others.
const (
	RelationImports    RelationKind = "imports"
	RelationCalls      RelationKind = "calls"
	RelationInherits   RelationKind = "inherits"
	RelationImplements RelationKind = "implements"
	RelationReferences RelationKind = "references"
	RelationTests      RelationKind = "tests"
)

type SymbolKind string

const (
	KindFunction  SymbolKind = "function"
	KindMethod    SymbolKind = "method"
	KindClass     SymbolKind = "class"
	KindInterface SymbolKind = "interface"
	KindStruct    SymbolKind = "struct"
	KindEnum      SymbolKind = "enum"
	KindType      SymbolKind = "type"
	KindModule    SymbolKind = "module"
)

func (k SymbolKind) Valid() bool {
	switch k {
	case KindFunction, KindMethod, KindModule:
		return true
	}
	return k.IsType()
}

// IsType reports whether the kind declares a type, which can own members.
func (k SymbolKind) IsType() bool {
	switch k {
	case KindClass, KindInterface, KindStruct, KindEnum, KindType:
		return true
	}
	return false
}

type Provider string

const (
	ProviderLocal  Provider = "local"
	ProviderGitHub Provider = "github"
)

// User is an account. There is exactly one workspace per account.
type User struct {
	ID        int64  `json:"-"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	Workspace int64  `json:"-"`
}

// Access says whether the user may still read a repository at its source.
type Access string

const (
	AccessOK     Access = "ok"
	AccessDenied Access = "denied"
	// AccessUnknown means GitHub could not be asked.
	AccessUnknown Access = "unknown"
)

type RepoStatus string

const (
	RepoRegistered RepoStatus = "registered"
	RepoIndexing   RepoStatus = "indexing"
	RepoReady      RepoStatus = "ready"
	RepoError      RepoStatus = "error"
)

type Repo struct {
	ID       int64    `json:"id"`
	Provider Provider `json:"provider"`
	// Path is a directory, or owner/name on GitHub.
	Path string `json:"path"`
	Name string `json:"name"`
	// Ref is the branch or commit that index runs read. It is empty for a local
	// repository, whose files are read as they are.
	Ref       string     `json:"ref"`
	Private   bool       `json:"private"`
	GitHubID  int64      `json:"-"`
	Access    Access     `json:"access"`
	Status    RepoStatus `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	// Meaning tells that code of this repository may be sent to the embedding
	// service. MeaningNote says what search by meaning does not cover.
	Meaning     bool   `json:"meaning"`
	MeaningNote string `json:"meaning_note,omitempty"`
	// MeaningAvailable tells whether this server has an embedding service.
	MeaningAvailable bool `json:"meaning_available"`
	// Revision is the snapshot that queries use by default. It is nil until the
	// first index run succeeds.
	Revision *Revision `json:"revision"`
}

// Revision is one complete, immutable index snapshot of a repository.
type Revision struct {
	ID        int64     `json:"id"`
	RepoID    int64     `json:"repo_id"`
	Commit    string    `json:"commit"`
	TreeHash  string    `json:"tree_hash"`
	IndexedAt time.Time `json:"indexed_at"`
	Counts    Counts    `json:"counts"`
	Languages []string  `json:"languages"`
}

type Counts struct {
	Files           int `json:"files"`
	Symbols         int `json:"symbols"`
	Edges           int `json:"edges"`
	ConfirmedEdges  int `json:"confirmed_edges"`
	ProbableEdges   int `json:"probable_edges"`
	UnresolvedCalls int `json:"unresolved_calls"`
	ExternalCalls   int `json:"external_calls"`
	Diagnostics     int `json:"diagnostics"`
}

// JSProject is what the configuration files of a JavaScript or TypeScript
// project say about imports.
type JSProject struct {
	Dir     string // The directory of the file, empty for the root.
	Package string // The name in package.json.
	// BaseURL and Paths come from tsconfig.json, relative to the root. HasBase
	// tells an empty base from none.
	HasBase bool
	BaseURL string
	Paths   map[string][]string
}

// RustPackage is what a Cargo.toml says about its package.
type RustPackage struct {
	Dir  string // The directory of the file, empty for the root.
	Name string
	Lib  string // The name of the library in code.
	// Roots are the files that start a crate and are named in the file. Cargo
	// finds others by their place.
	LibPath string
	Roots   []string
	Deps    map[string]string // Packages by the name used in code.
}

// Snapshot holds the records of one revision. IDs are only meaningful inside
// the snapshot; Symbol.Key is the identity that survives re-indexing.
type Snapshot struct {
	Files       []FileMeta
	Symbols     []Symbol
	Imports     []ImportRecord
	Calls       []CallSite
	Edges       []Edge
	Diagnostics []Diagnostic
	// Exports and Values, by file. They are only used to find the edges.
	Exports map[int64][]Export
	Values  map[int64][]Value
}

type FileMeta struct {
	ID          int64  `json:"-"`
	RelPath     string `json:"path"`
	Language    string `json:"language"`
	ContentHash string `json:"content_hash"`
	SizeBytes   int64  `json:"size_bytes"`
	ParseStatus string `json:"parse_status"`
	LineCount   int    `json:"line_count"`
	// Words are the stems of the words outside any symbol.
	Words []string `json:"-"`
}

const (
	ParseStatusParsed = "parsed"
	ParseStatusError  = "error"
)

// Diagnostic records something the index does not cover, and why.
type Diagnostic struct {
	File     string `json:"file"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

type Symbol struct {
	ID                  int64      `json:"-"`
	Key                 string     `json:"id"`
	FileID              int64      `json:"-"`
	Kind                SymbolKind `json:"kind"`
	Name                string     `json:"name"`
	QualifiedName       string     `json:"qualified_name"`
	Ordinal             int        `json:"ordinal"`
	ParentQualifiedName string     `json:"parent_qualified_name,omitempty"`
	ParentSymbolID      *int64     `json:"-"`
	ContentHash         string     `json:"content_hash,omitempty"`
	StartLine           int        `json:"start_line"`
	EndLine             int        `json:"end_line"`
	Signature           string     `json:"signature"`
	Doc                 string     `json:"doc,omitempty"`
	File                string     `json:"file,omitempty"`
	Language            string     `json:"language,omitempty"`
	// TextHash names the text that stands for it in a search by meaning.
	TextHash string `json:"-"`
	// Words are the stems of the words in the code.
	Words []string `json:"-"`
	// Bases and AssignedAttributes describe classes for the resolver.
	Bases              []string `json:"bases,omitempty"`
	AssignedAttributes []string `json:"assigned_attributes,omitempty"`
	// Implements names interfaces that serve only as types, as in TypeScript.
	Implements []string `json:"implements,omitempty"`
	// Rebound marks a declaration whose name is also bound to something else.
	Rebound bool `json:"rebound,omitempty"`
	// These describe functions in languages with overloading. They serve the
	// resolver and are not stored with a revision. Params holds the simple name
	// of each type, "?" for a type parameter, and "..." after a variable list.
	Params   []string `json:"params,omitempty"`
	Returns  string   `json:"returns,omitempty"`
	Static   bool     `json:"static,omitempty"`
	Abstract bool     `json:"abstract,omitempty"`
	Ref      string   `json:"ref,omitempty"`    // What calls use to name it, when that is not the qualified name.
	Access   string   `json:"access,omitempty"` // "private", "package" or empty for wider.
}

type ImportRecord struct {
	ID             int64  `json:"-"`
	FileID         int64  `json:"-"`
	RawPath        string `json:"raw_path"`
	ImportedName   string `json:"imported_name,omitempty"`
	Alias          string `json:"alias,omitempty"`
	ResolvedFileID *int64 `json:"-"`
	ResolvedFile   string `json:"resolved_file,omitempty"`
	Line           int    `json:"line"`
}

type CallSite struct {
	ID                int64  `json:"-"`
	FileID            int64  `json:"-"`
	File              string `json:"file,omitempty"`
	Language          string `json:"language,omitempty"`
	EnclosingSymbolID *int64 `json:"-"`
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
	// Args describes the type of each argument in the notation of the analyzer,
	// empty when it is not known. TargetLine is where the compiler found the function in this file.
	Args       []string `json:"args,omitempty"`
	TargetLine int      `json:"target_line,omitempty"`
}

type CallBinding string

const (
	BindingUnknown       CallBinding = ""
	BindingDirect        CallBinding = "direct"         // A declaration or import, named in Hint.
	BindingSelf          CallBinding = "self"           // The receiver is the enclosing method's own.
	BindingSuper         CallBinding = "super"          // The parent of the class named in Hint.
	BindingInstance      CallBinding = "instance"       // A value constructed by the class named in Hint.
	BindingPackage       CallBinding = "package"        // A member of the Go package path in Hint.
	BindingTyped         CallBinding = "typed"          // A type names the method (Go) or the class (others) in Hint.
	BindingInterface     CallBinding = "interface"      // An interface method; the target is dynamic.
	BindingValue         CallBinding = "value"          // A receiver whose type is not known.
	BindingFunctionValue CallBinding = "function_value" // A variable or expression holding a function.
	BindingAmbiguous     CallBinding = "ambiguous"      // The name is bound more than once.
	BindingUnbound       CallBinding = "unbound"        // Not bound in the file.
	BindingBuiltin       CallBinding = "builtin"        // Provided by the language or its platform.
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
	// Exports and Values are for languages whose files choose what others see.
	// They serve the resolver and are not stored with a revision.
	Exports []Export `json:"exports,omitempty"`
	Values  []Value  `json:"values,omitempty"`
}

// Export is a name that other files can import. Ref says what it stands for,
// in the notation of the analyzer.
type Export struct {
	Name string `json:"name"`
	Ref  string `json:"ref"`
}

// Value is a variable that holds an object of a known class. Exact means that
// it was constructed there, so it cannot be of a subclass.
type Value struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Exact bool   `json:"exact"`
}

type FileInput struct {
	RelPath    string `json:"path"`
	Language   string `json:"language"`
	Content    []byte `json:"content"`
	ModulePath string `json:"module_path,omitempty"`
	// Headers holds other files of the repository that are needed to read this
	// one, by path: what a C or C++ file includes, or the package of a Go file with
	// the packages it imports. HeadersKey names this set of files. IncludeDirs is
	// where C and C++ look for them.
	Headers     map[string]string `json:"headers,omitempty"`
	HeadersKey  string            `json:"headers_key,omitempty"`
	IncludeDirs []string          `json:"include_dirs,omitempty"`
}

// Edge is a relationship. Reason names the rule that established it.
type Edge struct {
	ID          int64
	SrcSymbolID *int64
	DstSymbolID *int64
	DstExternal *string
	Kind        RelationKind
	Confidence  Confidence
	Reason      string
	FileID      int64
	Line        int
	Col         int
	SrcQN       string
	DstQN       string
	SrcFile     string
	DstFile     string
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

type JobStatus string

const (
	JobQueued    JobStatus = "queued"
	JobRunning   JobStatus = "running"
	JobSucceeded JobStatus = "succeeded"
	JobFailed    JobStatus = "failed"
)

type IndexJob struct {
	ID           int64      `json:"id"`
	RepoID       int64      `json:"repo_id"`
	Mode         IndexMode  `json:"mode"`
	Status       JobStatus  `json:"status"`
	Phase        string     `json:"phase"`
	Attempt      int        `json:"attempt"`
	FilesTotal   int        `json:"files_total"`
	FilesDone    int        `json:"files_done"`
	ChangedFiles int        `json:"changed_files"`
	Error        string     `json:"error,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// IndexSummary describes one run. FilesChanged counts analysed files and
// FilesSkipped counts files whose earlier analysis was reused.
type IndexSummary struct {
	RepoID       int64     `json:"repo_id"`
	RevisionID   int64     `json:"revision_id"`
	Mode         IndexMode `json:"mode"`
	Commit       string    `json:"commit"`
	FilesTotal   int       `json:"files_total"`
	FilesChanged int       `json:"files_changed"`
	FilesSkipped int       `json:"files_skipped"`
	FilesRemoved int       `json:"files_removed"`
	FilesFailed  int       `json:"files_failed"`
	Counts
	DurationMS int64 `json:"duration_ms"`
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
	SymbolID      string `json:"symbol_id"`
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
	// Test marks code that belongs to tests.
	Test bool `json:"test"`
}

// RelatedTest is a test from which calls lead to a target. Symbol is nil for
// test code outside any named function. Path is the evidence, from the target
// to the last named function before the test or to the test itself.
type RelatedTest struct {
	Symbol     *Symbol          `json:"symbol,omitempty"`
	File       string           `json:"file"`
	Line       int              `json:"line"`
	Distance   int              `json:"distance"`
	Confidence Confidence       `json:"confidence"`
	Path       []ImpactPathNode `json:"path"`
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
	// Target is nil when the report is about several changed symbols.
	Target        *ImpactPathNode `json:"target,omitempty"`
	Direction     string          `json:"direction"`
	MaxDepth      int             `json:"max_depth"`
	Direct        []ImpactItem    `json:"direct"`
	Transitive    []ImpactItem    `json:"transitive"`
	ProbablePaths []ImpactItem    `json:"probable_paths"`
	Truncated     bool            `json:"truncated"`
	ScannedNodes  int             `json:"scanned_nodes"`
	Outcome       ImpactOutcome   `json:"outcome"`
	// FileScopeCallers run when a file is loaded and have no enclosing symbol.
	FileScopeCallers []ImpactCallSite `json:"file_scope_callers"`
	// UnresolvedCalls share a name with the target or a confirmed result
	// (downstream), or are made by one of them (upstream).
	UnresolvedCalls []ImpactCallSite `json:"unresolved_calls"`
	UnresolvedTotal int              `json:"unresolved_total"`
	// RelatedTests is empty upstream.
	RelatedTests      []RelatedTest `json:"related_tests"`
	RelatedTestsTotal int           `json:"related_tests_total"`
	Limitations       []string      `json:"limitations"`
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

// Folder is a directory that directly contains source files. Its path is empty
// for the repository root.
type Folder struct {
	Path      string   `json:"path"`
	Files     int      `json:"files"`
	Lines     int      `json:"lines"`
	Functions int      `json:"functions"`
	Types     int      `json:"types"`
	Languages []string `json:"languages"`
}

// FolderLink says that code in Source uses code in Target. Both are folders, or
// both are files. When both Imports
// and ConfirmedCalls are zero the link is only a guess.
type FolderLink struct {
	Source         string `json:"source"`
	Target         string `json:"target"`
	Imports        int    `json:"imports"`
	ConfirmedCalls int    `json:"confirmed_calls"`
	ProbableCalls  int    `json:"probable_calls"`
}

type FolderMap struct {
	Folders []Folder     `json:"folders"`
	Links   []FolderLink `json:"links"`
}

// SourceFile is one file in the view of a folder. Users counts the files with a
// confirmed use of it, and OutsideUsers those in other folders.
type SourceFile struct {
	Path         string `json:"path"`
	Language     string `json:"language"`
	Parsed       bool   `json:"parsed"`
	Lines        int    `json:"lines"`
	Functions    int    `json:"functions"`
	Types        int    `json:"types"`
	Users        int    `json:"users"`
	OutsideUsers int    `json:"outside_users"`
}

type FileMap struct {
	Files []SourceFile `json:"files"`
	Links []FolderLink `json:"links"`
}

// FileSymbol is a declaration and how often it is called.
type FileSymbol struct {
	Symbol         Symbol `json:"symbol"`
	ConfirmedCalls int    `json:"confirmed_calls"`
	ProbableCalls  int    `json:"probable_calls"`
}

type FileSymbols struct {
	Symbols []FileSymbol `json:"symbols"`
	Total   int          `json:"total"`
}

// FolderUse is one import or call between two folders or two files.
type FolderUse struct {
	Kind       RelationKind `json:"kind"`
	Confidence Confidence   `json:"confidence"`
	Reason     string       `json:"reason"`
	Caller     string       `json:"caller"`
	Callee     string       `json:"callee"`
	CalleeID   string       `json:"callee_id"`
	File       string       `json:"file"`
	Line       int          `json:"line"`
}

type FolderEvidence struct {
	Uses  []FolderUse `json:"uses"`
	Total int         `json:"total"`
}

type SymbolPage struct {
	Symbols    []Symbol `json:"symbols"`
	NextCursor string   `json:"next_cursor,omitempty"`
	Total      int      `json:"total"`
}

// Commit is a change recorded in Git.
type Commit struct {
	Hash     string       `json:"commit"`
	Author   string       `json:"author"`
	Time     time.Time    `json:"time"`
	Subject  string       `json:"subject"`
	Files    []CommitFile `json:"files"`
	FilesAll int          `json:"files_total"`
}

type CommitFile struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Status  string `json:"status"`
}

// FileCount is a file and the number of commits that changed it. Together
// counts those that also changed the file that was asked about.
type FileCount struct {
	Path     string `json:"path"`
	Changes  int    `json:"changes"`
	Together int    `json:"together,omitempty"`
}

// History describes what Git recorded. Files that changed together need not
// depend on each other.
type History struct {
	Commits         []Commit    `json:"commits"`
	Total           int         `json:"total"`   // Commits that match.
	Scanned         int         `json:"scanned"` // Commits that are stored.
	Note            string      `json:"note,omitempty"`
	MostChanged     []FileCount `json:"most_changed"`
	ChangedTogether []FileCount `json:"changed_together"`
}

// ChangedFile is a source file that differs between two states.
type ChangedFile struct {
	Path         string `json:"path"`
	OldPath      string `json:"old_path,omitempty"`
	Status       string `json:"status"`
	Language     string `json:"language"`
	AddedLines   int    `json:"added_lines"`
	RemovedLines int    `json:"removed_lines"`
	// OutsideSymbols tells that lines outside any function or type changed.
	OutsideSymbols bool `json:"outside_symbols"`
	// Unmapped explains why the changed symbols of the file are not known.
	Unmapped string   `json:"unmapped,omitempty"`
	Symbols  []string `json:"symbols"`
}

type ChangedSymbol struct {
	Symbol Symbol `json:"symbol"`
	Change string `json:"change"` // "added" or "modified".
}

// ChangePoint is one side of a comparison. Commit is empty for files that are
// not committed.
type ChangePoint struct {
	Name    string    `json:"name"`
	Commit  string    `json:"commit,omitempty"`
	Subject string    `json:"subject,omitempty"`
	Time    time.Time `json:"time,omitzero"`
}

type ChangeReport struct {
	Base         ChangePoint     `json:"base"`
	Head         ChangePoint     `json:"head"`
	Files        []ChangedFile   `json:"files"`
	FilesTotal   int             `json:"files_total"`
	Symbols      []ChangedSymbol `json:"symbols"`
	SymbolsTotal int             `json:"symbols_total"`
	// Removed is known only when the base has an index.
	Removed      []ImpactPathNode `json:"removed"`
	RemovedKnown bool             `json:"removed_known"`
	Impact       ImpactReport     `json:"impact"`
	Limitations  []string         `json:"limitations"`
}

// ContextItem is one piece of evidence in a context pack.
type ContextItem struct {
	Section string `json:"section"` // "source", "relationships", "tests" or "history".
	// Detail is "full", "excerpt" or "signature".
	Detail    string  `json:"detail"`
	Symbol    *Symbol `json:"symbol,omitempty"`
	File      string  `json:"file"`
	StartLine int     `json:"start_line"`
	EndLine   int     `json:"end_line"`
	// Reasons say why it was chosen, the strongest first.
	Reasons    []string   `json:"reasons"`
	Confidence Confidence `json:"confidence"`
	Score      float64    `json:"score"` // Relative to the best match, which has 1.
	Tokens     int        `json:"tokens"`
	Text       string     `json:"text,omitempty"`
}

type ContextOmission struct {
	SymbolID  string `json:"symbol_id,omitempty"`
	Name      string `json:"name"`
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Tokens    int    `json:"tokens"`
	Reason    string `json:"reason"` // "budget", "excerpted" or "unavailable".
}

// ContextTerm is a word of the task and the number of symbols that have it.
type ContextTerm struct {
	Word    string `json:"word"`
	Matches int    `json:"matches"`
}

type ContextFolder struct {
	Path    string `json:"path"`
	Symbols int    `json:"symbols"`
}

type ContextPack struct {
	RepositoryID int64  `json:"repository_id"`
	RevisionID   int64  `json:"revision_id"`
	Commit       string `json:"commit"`
	Task         string `json:"task"`
	Budget       int    `json:"token_budget"`
	Tokens       int    `json:"tokens"`
	// TokensExact is false while tokens are estimated from the text.
	TokensExact bool           `json:"tokens_exact"`
	Sections    map[string]int `json:"sections"` // Tokens by section.
	Terms       []ContextTerm  `json:"terms"`
	Items       []ContextItem  `json:"items"`
	// Affected lists the folders with code that uses the chosen code.
	Affected     []ContextFolder   `json:"affected"`
	Unresolved   []ImpactCallSite  `json:"unresolved"`
	Omitted      []ContextOmission `json:"omitted"`
	OmittedTotal int               `json:"omitted_total"`
	Limitations  []string          `json:"limitations"`
	// Text is the pack as an agent reads it.
	Text       string `json:"text"`
	DurationMS int64  `json:"duration_ms"`
}
