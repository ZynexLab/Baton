package protocol

import (
	"encoding/json"
	"time"
)

const Version = "1"

// Roles & Kinds
const (
	RoleAdmin  = "admin"
	RoleMember = "member"

	RoomKindDM    = "dm"
	RoomKindGroup = "group"
	RoomKindAgent = "agent"

	SenderUser   = "user"
	SenderBot    = "bot"
	SenderSystem = "system"

	MsgKindText       = "text"
	MsgKindPlan       = "plan"
	MsgKindDelivery   = "delivery"
	MsgKindReview     = "review"
	MsgKindPermission = "permission"
	MsgKindQuote      = "quote"
	MsgKindImage      = "image"
	MsgKindFile       = "file"
	MsgKindReceipt    = "receipt"
	MsgKindStatus     = "status"

	AttemptQueued            = "queued"
	AttemptDispatched        = "dispatched"
	AttemptRunning           = "running"
	AttemptWaitingPermission = "waiting_permission"
	AttemptCompleted         = "completed"
	AttemptFailed            = "failed"
	AttemptInterrupted       = "interrupted"
	AttemptCancelled         = "cancelled"
	AttemptExpired           = "expired"

	StagePlan    = "plan"
	StageExecute = "execute"
	StageReview  = "review"
	StageCommand = "command"

	BotKindCodex       = "codex"
	BotKindDSH         = "dsh"
	BotKindAntigravity = "antigravity"
	BotKindBuiltin     = "builtin"
	BotKindScript      = "script"

	AccessOwnerOnly  = "owner_only"
	AccessAllMembers = "all_members"
)

type User struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	AvatarColor string    `json:"avatar_color"`
	CreatedAt   time.Time `json:"created_at"`
}

type SessionInfo struct {
	ID         string    `json:"id"`
	DeviceName string    `json:"device_name"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Current    bool      `json:"current"`
}

type Invite struct {
	Code      string     `json:"code"`
	Role      string     `json:"role"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedBy    string     `json:"used_by,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
}

type WorkspaceSpec struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	ReadOnly       bool   `json:"read_only,omitempty"`
	AutoDiscovered bool   `json:"auto_discovered,omitempty"`
}

type BotSpec struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Kind              string   `json:"kind"` // codex | dsh | antigravity | builtin | script
	Description       string   `json:"description,omitempty"`
	Triggers          []string `json:"triggers,omitempty"`
	RequiresWorkspace bool     `json:"requires_workspace,omitempty"`
	Available         bool     `json:"available"`
	AuthReady         bool     `json:"auth_ready"`
	StatusNote        string   `json:"status_note,omitempty"`
	ExternalService   string   `json:"external_service,omitempty"`
}

type Node struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	OS             string          `json:"os"`
	Arch           string          `json:"arch"`
	OwnerUserID    string          `json:"owner_user_id"`
	Online         bool            `json:"online"`
	LastSeenAt     *time.Time      `json:"last_seen_at,omitempty"`
	Workspaces     []WorkspaceSpec `json:"workspaces"`
	WorkspaceRoots []string        `json:"workspace_roots,omitempty"`
	Bots           []BotSpec       `json:"bots"`
	CreatedAt      time.Time       `json:"created_at"`
	RevokedAt      *time.Time      `json:"revoked_at,omitempty"`
}

type NodePairingCode struct {
	Code      string    `json:"code"`
	CreatedBy string    `json:"created_by"`
	ExpiresAt time.Time `json:"expires_at"`
}

type BotBinding struct {
	ID                  string    `json:"id"`
	RoomID              string    `json:"room_id"`
	NodeID              string    `json:"node_id"`
	NodeName            string    `json:"node_name"`
	NodeOnline          bool      `json:"node_online"`
	BotID               string    `json:"bot_id"`
	BotName             string    `json:"bot_name"`
	BotKind             string    `json:"bot_kind"`
	WorkspaceID         string    `json:"workspace_id,omitempty"`
	WorkspaceLabel      string    `json:"workspace_label,omitempty"`
	AccessPolicy        string    `json:"access_policy"` // owner_only | all_members
	AutoReviewBindingID string    `json:"auto_review_binding_id,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
}

type RoomMember struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	AvatarColor string `json:"avatar_color"`
	Role        string `json:"role"`
}

type Room struct {
	ID            string       `json:"id"`
	Kind          string       `json:"kind"`
	Name          string       `json:"name"`
	Description   string       `json:"description,omitempty"`
	CreatedBy     string       `json:"created_by"`
	CreatedAt     time.Time    `json:"created_at"`
	LastMessageAt *time.Time   `json:"last_message_at,omitempty"`
	LastPreview   string       `json:"last_preview,omitempty"`
	UnreadCount   int          `json:"unread_count"`
	LastReadSeq   int64        `json:"last_read_seq"`
	Members       []RoomMember `json:"members"`
	Bindings      []BotBinding `json:"bindings"`
}

type Attachment struct {
	ID        string    `json:"id"`
	RoomID    string    `json:"room_id"`
	Kind      string    `json:"kind"` // image | diff | log | file
	Name      string    `json:"name"`
	Mime      string    `json:"mime"`
	Size      int64     `json:"size"`
	Width     int       `json:"width,omitempty"`
	Height    int       `json:"height,omitempty"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

type ReactionSummary struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	Mine  bool   `json:"mine"`
}

type PermissionOption struct {
	OptionID string `json:"option_id"`
	Name     string `json:"name"`
	Kind     string `json:"kind,omitempty"`
}

type PermissionRequest struct {
	ID             string             `json:"id"`
	AttemptID      string             `json:"attempt_id"`
	RoomID         string             `json:"room_id"`
	MessageID      string             `json:"message_id"`
	ToolCallID     string             `json:"tool_call_id,omitempty"`
	Title          string             `json:"title"`
	ToolName       string             `json:"tool_name,omitempty"`
	Arguments      string             `json:"arguments,omitempty"`
	Options        []PermissionOption `json:"options"`
	Status         string             `json:"status"` // pending | resolved | cancelled
	ChosenOptionID string             `json:"chosen_option_id,omitempty"`
	ResolvedBy     string             `json:"resolved_by,omitempty"`
	ResolvedByName string             `json:"resolved_by_name,omitempty"`
	ResolvedAt     *time.Time         `json:"resolved_at,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`
}

type Message struct {
	ID          string             `json:"id"`
	Seq         int64              `json:"seq"`
	RoomID      string             `json:"room_id"`
	SenderType  string             `json:"sender_type"` // user | bot | system
	SenderID    string             `json:"sender_id"`
	SenderName  string             `json:"sender_name"`
	AvatarColor string             `json:"avatar_color,omitempty"`
	Kind        string             `json:"kind"`
	Text        string             `json:"text"`
	ReplyToID   string             `json:"reply_to_id,omitempty"`
	TaskID      string             `json:"task_id,omitempty"`
	AttemptID   string             `json:"attempt_id,omitempty"`
	Metadata    json.RawMessage    `json:"metadata,omitempty"`
	Attachments []Attachment       `json:"attachments"`
	Reactions   []ReactionSummary  `json:"reactions"`
	Permission  *PermissionRequest `json:"permission,omitempty"`
	CreatedAt   time.Time          `json:"created_at"`
}

type Task struct {
	ID              string    `json:"id"`
	RoomID          string    `json:"room_id"`
	Title           string    `json:"title"`
	CreatedBy       string    `json:"created_by"`
	SourceMessageID string    `json:"source_message_id,omitempty"`
	WorkflowID      string    `json:"workflow_id"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Attempts        []Attempt `json:"attempts,omitempty"`
}

type Attempt struct {
	ID                  string    `json:"id"`
	TaskID              string    `json:"task_id"`
	RoomID              string    `json:"room_id"`
	Stage               string    `json:"stage"`
	BindingID           string    `json:"binding_id"`
	NodeID              string    `json:"node_id"`
	NodeName            string    `json:"node_name,omitempty"`
	BotID               string    `json:"bot_id"`
	BotName             string    `json:"bot_name,omitempty"`
	BotKind             string    `json:"bot_kind,omitempty"`
	WorkspaceID         string    `json:"workspace_id,omitempty"`
	WorkspaceLabel      string    `json:"workspace_label,omitempty"`
	RequestID           string    `json:"request_id,omitempty"`
	State               string    `json:"state"`
	Instruction         string    `json:"instruction"`
	PlanText            string    `json:"plan_text,omitempty"`
	SourceMessageID     string    `json:"source_message_id,omitempty"`
	DeliveryArtifactID  string    `json:"delivery_artifact_id,omitempty"`
	AutoReviewBindingID string    `json:"auto_review_binding_id,omitempty"`
	ContinueSession     bool      `json:"continue_session"`
	ResultText          string    `json:"result_text,omitempty"`
	ErrorText           string    `json:"error_text,omitempty"`
	Logs                string    `json:"logs,omitempty"`
	CreatedBy           string    `json:"created_by"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// Client WebSocket Event
type WSEvent struct {
	Seq     int64       `json:"seq"`
	Type    string      `json:"type"`
	RoomID  string      `json:"room_id,omitempty"`
	Payload interface{} `json:"payload"`
}

// Runner Control Plane Messages
type RunnerEnvelope struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type RunnerHello struct {
	Name           string          `json:"name"`
	OS             string          `json:"os"`
	Arch           string          `json:"arch"`
	Workspaces     []WorkspaceSpec `json:"workspaces"`
	WorkspaceRoots []string        `json:"workspace_roots,omitempty"`
	Bots           []BotSpec       `json:"bots"`
}

type GitSyncContext struct {
	Enabled        bool   `json:"enabled"`
	GiteaURL       string `json:"gitea_url"`
	GiteaToken     string `json:"gitea_token"`
	Owner          string `json:"owner"`
	RepoName       string `json:"repo_name,omitempty"`
	Branch         string `json:"branch,omitempty"`
	PreSyncBranch  string `json:"pre_sync_branch,omitempty"`
	AutoCreateRepo bool   `json:"auto_create_repo"`
}

type AttemptDispatch struct {
	AttemptID          string          `json:"attempt_id"`
	TaskID             string          `json:"task_id"`
	RoomID             string          `json:"room_id"`
	Stage              string          `json:"stage"`
	BotID              string          `json:"bot_id"`
	BotKind            string          `json:"bot_kind"`
	WorkspaceID        string          `json:"workspace_id,omitempty"`
	Instruction        string          `json:"instruction"`
	PlanText           string          `json:"plan_text,omitempty"`
	DeliveryArtifactID string          `json:"delivery_artifact_id,omitempty"`
	ContinueSession    bool            `json:"continue_session"`
	Attachments        []Attachment    `json:"attachments,omitempty"`
	GitSync            *GitSyncContext `json:"git_sync,omitempty"`
}

type AttemptAck struct {
	AttemptID string `json:"attempt_id"`
	Seq       int64  `json:"seq"`
}

type AttemptProgress struct {
	AttemptID string `json:"attempt_id"`
	Seq       int64  `json:"seq"`
	Summary   string `json:"summary,omitempty"`
	Chunk     string `json:"chunk,omitempty"`
}

type RunnerPermissionRequest struct {
	PermissionID string             `json:"permission_id"`
	AttemptID    string             `json:"attempt_id"`
	ToolCallID   string             `json:"tool_call_id,omitempty"`
	Title        string             `json:"title"`
	ToolName     string             `json:"tool_name,omitempty"`
	Arguments    string             `json:"arguments,omitempty"`
	Options      []PermissionOption `json:"options"`
}

type RunnerPermissionDecision struct {
	PermissionID string `json:"permission_id"`
	AttemptID    string `json:"attempt_id"`
	OptionID     string `json:"option_id"`
	Cancelled    bool   `json:"cancelled,omitempty"`
}

type AttemptResult struct {
	AttemptID          string          `json:"attempt_id"`
	Seq                int64           `json:"seq"`
	State              string          `json:"state"` // completed | failed | interrupted | cancelled
	Kind               string          `json:"kind,omitempty"`
	Text               string          `json:"text,omitempty"`
	Error              string          `json:"error,omitempty"`
	Logs               string          `json:"logs,omitempty"`
	DeliveryArtifactID string          `json:"delivery_artifact_id,omitempty"`
	AttachmentIDs      []string        `json:"attachment_ids,omitempty"`
	Metadata           json.RawMessage `json:"metadata,omitempty"`
	SessionBound       bool            `json:"session_bound,omitempty"`
}

type AttemptCancel struct {
	AttemptID string `json:"attempt_id"`
}

type CodexReadPlansRequest struct {
	RequestID string `json:"request_id"`
	Link      string `json:"link"`
	Cursor    string `json:"cursor,omitempty"`
}

type CodexPlanItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type CodexReadPlansResult struct {
	RequestID string          `json:"request_id"`
	Thread    string          `json:"thread,omitempty"`
	Workspace string          `json:"workspace,omitempty"`
	Items     []CodexPlanItem `json:"items,omitempty"`
	Cursor    string          `json:"cursor,omitempty"`
	Error     string          `json:"error,omitempty"`
}

type RunnerWorkspaceUpdate struct {
	RequestID string `json:"request_id"`
	Action    string `json:"action"` // add | remove | add_root | remove_root | refresh
	ID        string `json:"id,omitempty"`
	Label     string `json:"label,omitempty"`
	Path      string `json:"path,omitempty"`
	ReadOnly  bool   `json:"read_only,omitempty"`
}

type RunnerWorkspaceResult struct {
	RequestID string `json:"request_id"`
	Error     string `json:"error,omitempty"`
}

type GitSyncRequest struct {
	RequestID   string `json:"request_id"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	RepoName    string `json:"repo_name"`
	Branch      string `json:"branch"`
	GiteaURL    string `json:"gitea_url"`
	GiteaToken  string `json:"gitea_token"`
	Owner       string `json:"owner"`
}

type GitSyncResult struct {
	RequestID   string `json:"request_id"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Commit      string `json:"commit,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Error       string `json:"error,omitempty"`
}

type GiteaConfig struct {
	Enabled        bool   `json:"enabled"`
	URL            string `json:"url"`
	Token          string `json:"token,omitempty"`
	TokenSet       bool   `json:"token_set"`
	Owner          string `json:"owner"`
	AutoCreateRepo bool   `json:"auto_create_repo"`
	AutoSyncCode   bool   `json:"auto_sync_code"`
	AutoArchive    bool   `json:"auto_archive"`
	ArchiveRepo    string `json:"archive_repo"`
}
