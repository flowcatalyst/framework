package adminui

// The wire of the admin operations the pages call (admin contract sections 4 and 10 to 12): structural
// copies of the server's schemas, decoded from the operations' answers. An unknown field is ignored; an
// absent optional one is the zero value.

// pageOf is a list answer (Page<T>): the items and the cursor of the next page.
type pageOf[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor"`
}

type checkView struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Critical bool   `json:"critical"`
}

type aboutView struct {
	Application string      `json:"application"`
	Framework   string      `json:"framework"`
	Environment string      `json:"environment"`
	StartedAt   string      `json:"startedAt"`
	Ready       bool        `json:"ready"`
	Checks      []checkView `json:"checks"`
}

type configSettingView struct {
	Key         string  `json:"key"`
	Module      string  `json:"module"`
	Type        string  `json:"type"`
	Secret      bool    `json:"secret"`
	Required    bool    `json:"required"`
	State       string  `json:"state"`
	Source      string  `json:"source"`
	Value       *string `json:"value"`
	Withheld    bool    `json:"withheld"`
	Description string  `json:"description"`
}

type configView struct {
	Environment string              `json:"environment"`
	Total       int                 `json:"total"`
	Set         int                 `json:"set"`
	Defaulted   int                 `json:"defaulted"`
	Unset       int                 `json:"unset"`
	Settings    []configSettingView `json:"settings"`
	Health      struct {
		Ready  bool        `json:"ready"`
		Checks []checkView `json:"checks"`
	} `json:"health"`
}

type eventTypeView struct {
	ID           string `json:"id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Subdomain    string `json:"subdomain"`
	Aggregate    string `json:"aggregate"`
	Event        string `json:"event"`
	Status       string `json:"status"`
	VersionCount int    `json:"versionCount"`
}

type specVersionView struct {
	Version string  `json:"version"`
	Status  string  `json:"status"`
	Schema  *string `json:"schema"`
}

type eventTypeDetailView struct {
	EventType eventTypeView     `json:"eventType"`
	Versions  []specVersionView `json:"versions"`
}

type roleView struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DisplayName     string `json:"displayName"`
	Description     string `json:"description"`
	Source          string `json:"source"`
	ClientManaged   bool   `json:"clientManaged"`
	PermissionCount int    `json:"permissionCount"`
}

type roleDetailView struct {
	Role        roleView `json:"role"`
	Permissions []string `json:"permissions"`
}

type userView struct {
	ID          string   `json:"id"`
	Email       string   `json:"email"`
	Name        string   `json:"name"`
	Active      bool     `json:"active"`
	ClientID    string   `json:"clientId"`
	IdpType     string   `json:"idpType"`
	Roles       []string `json:"roles"`
	Invitation  string   `json:"invitation"`
	LastLoginAt string   `json:"lastLoginAt"`
	CreatedAt   string   `json:"createdAt"`
}

type invitationView struct {
	UserID    string   `json:"userId"`
	Email     string   `json:"email"`
	Name      string   `json:"name"`
	ClientID  string   `json:"clientId"`
	Roles     []string `json:"roles"`
	Status    string   `json:"status"`
	CreatedAt string   `json:"createdAt"`
	ExpiresAt string   `json:"expiresAt"`
}

// inviteBody is the body of inviteAdminUser.
type inviteBody struct {
	Email            string   `json:"email"`
	Name             string   `json:"name"`
	ClientID         string   `json:"clientId"`
	Roles            []string `json:"roles"`
	SendInvitation   bool     `json:"sendInvitation"`
	ReturnInviteLink bool     `json:"returnInviteLink"`
}

type inviteResultView struct {
	ID             string `json:"id"`
	InvitationSent bool   `json:"invitationSent"`
	InviteLink     string `json:"inviteLink"`
}

type resendBody struct {
	ReturnInviteLink bool `json:"returnInviteLink"`
}

type resendResultView struct {
	ExpiresAt  string `json:"expiresAt"`
	InviteLink string `json:"inviteLink"`
}

type eventView struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Source        string `json:"source"`
	Subject       string `json:"subject"`
	Time          string `json:"time"`
	MessageGroup  string `json:"messageGroup"`
	CorrelationID string `json:"correlationId"`
	ClientID      string `json:"clientId"`
}

type contextEntryView struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type dispatchJobView struct {
	ID             string `json:"id"`
	EventID        string `json:"eventId"`
	SubscriptionID string `json:"subscriptionId"`
	ClientID       string `json:"clientId"`
	Code           string `json:"code"`
	Status         string `json:"status"`
	Kind           string `json:"kind"`
	TargetURL      string `json:"targetUrl"`
	Mode           string `json:"mode"`
	MessageGroup   string `json:"messageGroup"`
	Descriptor     string `json:"descriptor"`
	CreatedAt      string `json:"createdAt"`
	LastAttemptAt  string `json:"lastAttemptAt"`
	CompletedAt    string `json:"completedAt"`
	AttemptCount   int    `json:"attemptCount"`
}

type eventDetailView struct {
	Event         eventView          `json:"event"`
	Data          *string            `json:"data"`
	DataTruncated bool               `json:"dataTruncated"`
	Context       []contextEntryView `json:"context"`
	CausationID   string             `json:"causationId"`
	DispatchJobs  []dispatchJobView  `json:"dispatchJobs"`
}

type attemptView struct {
	AttemptNumber         int     `json:"attemptNumber"`
	AttemptedAt           string  `json:"attemptedAt"`
	CompletedAt           string  `json:"completedAt"`
	DurationMillis        *int64  `json:"durationMillis"`
	ResponseCode          *int    `json:"responseCode"`
	ResponseBody          *string `json:"responseBody"`
	ResponseBodyTruncated bool    `json:"responseBodyTruncated"`
	Success               bool    `json:"success"`
	ErrorMessage          string  `json:"errorMessage"`
	ErrorType             string  `json:"errorType"`
}

type dispatchJobDetailView struct {
	Job            dispatchJobView `json:"job"`
	Protocol       string          `json:"protocol"`
	TimeoutSeconds *int            `json:"timeoutSeconds"`
	MaxRetries     *int            `json:"maxRetries"`
	RetryStrategy  string          `json:"retryStrategy"`
	LastError      string          `json:"lastError"`
	Attempts       []attemptView   `json:"attempts"`
}
