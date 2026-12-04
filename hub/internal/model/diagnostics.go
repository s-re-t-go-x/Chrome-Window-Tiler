package model

// RectDelta represents (A - B) across all 4 rectangle components.
type RectDelta struct {
	DL int `json:"dl"`
	DT int `json:"dt"`
	DW int `json:"dw"`
	DH int `json:"dh"`
}

func ComputeRectDelta(a, b Rect) RectDelta {
	return RectDelta{
		DL: a.Left - b.Left,
		DT: a.Top - b.Top,
		DW: a.Width - b.Width,
		DH: a.Height - b.Height,
	}
}

func (d RectDelta) MaxAbs() int {
	m := absDelta(d.DL)
	if v := absDelta(d.DT); v > m {
		m = v
	}
	if v := absDelta(d.DW); v > m {
		m = v
	}
	if v := absDelta(d.DH); v > m {
		m = v
	}
	return m
}

func absDelta(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// RelayEvent records a lightweight in-memory WebSocket lifecycle or command event.
type RelayEvent struct {
	TS         int64  `json:"ts"`
	Kind       string `json:"kind"`
	ProfileUID string `json:"profileUid,omitempty"`
	ConnID     int64  `json:"connId,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// CarrierVerification records the post-apply actual window verification for one carrier.
type CarrierVerification struct {
	CarrierID  string     `json:"carrierId,omitempty"`
	WindowID   int        `json:"windowId,omitempty"`
	TargetRect *Rect      `json:"targetRect,omitempty"`
	ActualRect *Rect      `json:"actualRect,omitempty"`
	State      string     `json:"state,omitempty"`
	Delta      *RectDelta `json:"delta,omitempty"`
	Matched    bool       `json:"matched"`
	Retries    int        `json:"retries"`
	Error      string     `json:"error,omitempty"`
}

// ApplyProfileTrace records one profile's execution result during an Apply run.
type ApplyProfileTrace struct {
	ProfileUID       string                         `json:"profileUid"`
	ProfileAlias     string                         `json:"profileAlias"`
	ScopedCarrierIDs []string                       `json:"scopedCarrierIds,omitempty"`
	SentRects        map[string]LayoutRect          `json:"sentRects,omitempty"`
	AlignedCount     int                            `json:"alignedCount"`
	MatchedCount     int                            `json:"matchedCount"`
	MismatchCount    int                            `json:"mismatchCount"`
	Verifications    map[string]CarrierVerification `json:"verifications,omitempty"`
	Error            string                         `json:"error,omitempty"`
	DurationMs       int64                          `json:"durationMs"`
}

// InferBucketCandidateTrace records why a candidate rule matched or was rejected in infer.go.
type InferBucketCandidateTrace struct {
	Stage        string `json:"stage"`
	StrategyType string `json:"strategyType"`
	RuleSummary  string `json:"ruleSummary"`
	Matched      bool   `json:"matched"`
	Sparse       bool   `json:"sparse,omitempty"`
	Overflowed   bool   `json:"overflowed,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// InferBucketTrace records one size-clustered bucket in infer.go.
type InferBucketTrace struct {
	DisplayIndex  int                         `json:"displayIndex"`
	CarrierIDs    []string                    `json:"carrierIds"`
	RepWidth      int                         `json:"repWidth"`
	RepHeight     int                         `json:"repHeight"`
	MatchedRule   string                      `json:"matchedRule,omitempty"`
	FellToScatter bool                        `json:"fellToScatter"`
	Candidates    []InferBucketCandidateTrace `json:"candidates,omitempty"`
}

// InferProfileTrace records how infer.go classified a profile's desktop capture.
type InferProfileTrace struct {
	ProfileUID                   string             `json:"profileUid"`
	ProfileAlias                 string             `json:"profileAlias,omitempty"`
	SampledCount                 int                `json:"sampledCount"`
	UnsampledCount               int                `json:"unsampledCount"`
	UnboundWindowCount           int                `json:"unboundWindowCount"`
	Buckets                      []InferBucketTrace `json:"buckets,omitempty"`
	ScatterCount                 int                `json:"scatterCount"`
	ScatterOutcome               string             `json:"scatterOutcome,omitempty"`
	CrossProfileRetried          bool               `json:"crossProfileRetried,omitempty"`
	CrossProfileFallbackFreeform bool               `json:"crossProfileFallbackFreeform,omitempty"`
	MismatchedCarriers           []string           `json:"mismatchedCarriers,omitempty"`
}

// RunTrace records one recent Apply or Capture operation in Hub memory.
type RunTrace struct {
	ID            string              `json:"id"`
	Kind          string              `json:"kind"` // "apply" | "capture"
	TS            int64               `json:"ts"`
	DurationMs    int64               `json:"durationMs"`
	Scope         string              `json:"scope,omitempty"`
	OK            bool                `json:"ok"`
	Message       string              `json:"message"`
	Errors        []string            `json:"errors,omitempty"`
	ApplyProfiles []ApplyProfileTrace `json:"applyProfiles,omitempty"`
	InferProfiles []InferProfileTrace `json:"inferProfiles,omitempty"`
}

// ExtensionInspectionCarrier is the URL-free per-carrier payload from INSPECT_LAYOUT.
type ExtensionInspectionCarrier struct {
	CarrierID       string `json:"carrierId"`
	Title           string `json:"title"`
	Selected        bool   `json:"selected"`
	TabCount        int    `json:"tabCount"`
	Bound           bool   `json:"bound"`
	WindowID        int    `json:"windowId,omitempty"`
	WindowState     string `json:"windowState,omitempty"`
	ActualBounds    *Rect  `json:"actualBounds,omitempty"`
	LocalPlanRect   *Rect  `json:"localPlanRect,omitempty"`
	LocalOverflowed bool   `json:"localOverflowed,omitempty"`
}

// ExtensionInspectionWindow is a live Chrome normal window reported by INSPECT_LAYOUT (no URLs).
type ExtensionInspectionWindow struct {
	WindowID        int      `json:"windowId"`
	State           string   `json:"state"`
	Focused         bool     `json:"focused"`
	TabCount        int      `json:"tabCount"`
	Bounds          Rect     `json:"bounds"`
	BoundCarrierIDs []string `json:"boundCarrierIds,omitempty"`
}

// ExtensionInspectionPayload is the read-only response of INSPECT_LAYOUT.
type ExtensionInspectionPayload struct {
	ActivePresetID string                       `json:"activePresetId"`
	DefaultRule    *ZoneRule                    `json:"defaultRule,omitempty"`
	Options        ExtensionOptions             `json:"options"`
	AnchorWindowID int                          `json:"anchorWindowId,omitempty"`
	ActiveBounds   *Rect                        `json:"activeBounds,omitempty"`
	Displays       []DisplayInfo                `json:"displays,omitempty"`
	LocalPlanError string                       `json:"localPlanError,omitempty"`
	Carriers       []ExtensionInspectionCarrier `json:"carriers"`
	LiveWindows    []ExtensionInspectionWindow  `json:"liveWindows"`
}

// ProfileInspectionSummary summarizes live inspection status per profile.
type ProfileInspectionSummary struct {
	ProfileUID     string        `json:"profileUid"`
	ProfileAlias   string        `json:"profileAlias"`
	Paused         bool          `json:"paused"`
	InspectOK      bool          `json:"inspectOk"`
	InspectError   string        `json:"inspectError,omitempty"`
	ActivePresetID string        `json:"activePresetId,omitempty"`
	AnchorWindowID int           `json:"anchorWindowId,omitempty"`
	ActiveBounds   *Rect         `json:"activeBounds,omitempty"`
	DefaultRule    *ZoneRule     `json:"defaultRule,omitempty"`
	ExtOptions     *ExtensionOptions `json:"extOptions,omitempty"`
	ExtDisplays    []DisplayInfo `json:"extDisplays,omitempty"`
	LocalPlanError string        `json:"localPlanError,omitempty"`
	LiveWinCount   int           `json:"liveWindowCount"`
}

// DiagnosticAnomaly highlights a concrete discrepancy for fast AI diagnosis.
type DiagnosticAnomaly struct {
	Code         string         `json:"code"`
	Severity     string         `json:"severity"` // "error" | "warn" | "info"
	ProfileUID   string         `json:"profileUid,omitempty"`
	ProfileAlias string         `json:"profileAlias,omitempty"`
	CarrierID    string         `json:"carrierId,omitempty"`
	ZoneID       string         `json:"zoneId,omitempty"`
	Message      string         `json:"message"`
	Detail       map[string]any `json:"detail,omitempty"`
}

// DiagnosticComparisonRow aligns extension local plan, Hub plan, and live actual bounds.
type DiagnosticComparisonRow struct {
	UnitID         string      `json:"unitId"`
	ProfileUID     string      `json:"profileUid"`
	ProfileAlias   string      `json:"profileAlias"`
	CarrierID      string      `json:"carrierId"`
	Title          string      `json:"title"`
	Selected       bool        `json:"selected"`
	ZoneID         string      `json:"zoneId"`
	ZoneName       string      `json:"zoneName,omitempty"`
	ZoneRule       *ZoneRule   `json:"zoneRule,omitempty"`
	DisplayIndex   int         `json:"displayIndex"`
	SortRank       string      `json:"sortRank,omitempty"`
	Bound          bool        `json:"bound"`
	WindowID       int         `json:"windowId,omitempty"`
	WindowState    string      `json:"windowState,omitempty"`
	ExtLocalPlan   *LayoutRect `json:"extLocalPlan,omitempty"`
	HubPlan        *LayoutRect `json:"hubPlan,omitempty"`
	LiveActual     *Rect       `json:"liveActual,omitempty"`
	ActualMinusHub *RectDelta  `json:"actualMinusHub,omitempty"`
	HubMinusExt    *RectDelta  `json:"hubMinusExt,omitempty"`
	AnomalyCodes   []string    `json:"anomalyCodes,omitempty"`
}

// DiagnosticUntrackedWindow records an open normal browser window not bound to any carrier.
type DiagnosticUntrackedWindow struct {
	ProfileUID   string `json:"profileUid"`
	ProfileAlias string `json:"profileAlias"`
	WindowID     int    `json:"windowId"`
	State        string `json:"state"`
	Focused      bool   `json:"focused"`
	TabCount     int    `json:"tabCount"`
	Bounds       Rect   `json:"bounds"`
}

// DiagnosticsMeta captures global environment and display baselines.
type DiagnosticsMeta struct {
	GlobalSettings GlobalDesktopSettings `json:"globalSettings"`
	DisplaySource  string                `json:"displaySource"`
	HubDisplays    []DisplayInfo         `json:"hubDisplays"`
	OnlineProfiles int                   `json:"onlineProfiles"`
	ZoneCount      int                   `json:"zoneCount"`
	URLsExcluded   bool                  `json:"urlsExcluded"`
}

// DiagnosticsSummary gives a quick top-level count for AI triage.
type DiagnosticsSummary struct {
	TotalComparedCarriers int            `json:"totalComparedCarriers"`
	AnomalyCount          int            `json:"anomalyCount"`
	AnomalyByCode         map[string]int `json:"anomalyByCode"`
	UntrackedWindowCount  int            `json:"untrackedWindowCount"`
	RecentRunCount        int            `json:"recentRunCount"`
	RecentWsEventCount    int            `json:"recentWsEventCount"`
}

// DiagnosticsAIGuide embeds concise project context so any AI without repo access can analyze the bundle accurately.
type DiagnosticsAIGuide struct {
	ProjectSummary string            `json:"projectSummary"`
	CoordinateRules []string         `json:"coordinateRules"`
	FieldMeanings   map[string]string `json:"fieldMeanings"`
	TriageSteps     []string         `json:"triageSteps"`
}

// DiagnosticsBundle is the single JSON file exported for AI troubleshooting (zero URLs).
type DiagnosticsBundle struct {
	Format               string                      `json:"format"`
	Version              int                         `json:"version"`
	ExportedAt           string                      `json:"exportedAt"`
	AIGuide              *DiagnosticsAIGuide         `json:"aiGuide,omitempty"`
	Meta                 DiagnosticsMeta             `json:"meta"`
	Summary              DiagnosticsSummary          `json:"summary"`
	Anomalies            []DiagnosticAnomaly         `json:"anomalies"`
	Comparison           []DiagnosticComparisonRow   `json:"comparison"`
	UntrackedLiveWindows []DiagnosticUntrackedWindow `json:"untrackedLiveWindows"`
	ProfileInspections   []ProfileInspectionSummary  `json:"profileInspections"`
	RecentRuns           []RunTrace                  `json:"recentRuns"`
	RecentWsEvents       []RelayEvent                `json:"recentWsEvents"`
}
