package main

type Admin struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	PassHash  string `json:"passHash"`
	Role      string `json:"role"` // owner | admin
	TotpEnc   string `json:"totpEnc,omitempty"`
	TotpOn    bool   `json:"totpOn"`
	LastStep  int64  `json:"lastStep,omitempty"`
	Revoked   bool   `json:"revoked,omitempty"`
	Created   int64  `json:"created"`
	CreatedBy string `json:"createdBy,omitempty"`
	LastLogin int64  `json:"lastLogin,omitempty"`
	VideoCnt  int64  `json:"vc,omitempty"`
}

type EarnState struct {
	Day  string `json:"day"`
	N    int    `json:"n"`
	Last int64  `json:"last"`
}

// User is an app install identified by a server-issued id (no login in the app).
// NOTE: never Set() a whole User after creation; credit is changed by CAS on users/{id}/credit.
type User struct {
	ID        string     `json:"id"`
	HW        string     `json:"hw"`
	Pub       string     `json:"pub"`
	Credit    int64      `json:"credit"`
	Earned    int64      `json:"earned,omitempty"`
	Purchased int64      `json:"purchased,omitempty"`
	Created   int64      `json:"created"`
	LastSeen  int64      `json:"lastSeen"`
	IP        string     `json:"ip"`
	Day       string     `json:"day"`
	Ver       int        `json:"ver"`
	Pkg       string     `json:"pkg,omitempty"`
	Model     string     `json:"model,omitempty"`
	Banned    bool       `json:"banned,omitempty"`
	BanReason string     `json:"banReason,omitempty"`
	Rebinds   int        `json:"rebinds,omitempty"`
	Flags     []string   `json:"flags,omitempty"`
	Browsers  []string   `json:"browsers,omitempty"`
	Earn      *EarnState `json:"earn,omitempty"`
}

type Part struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Dur   int    `json:"dur,omitempty"`
}

type Episode struct {
	ID    string `json:"id"`
	N     int    `json:"n"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Thumb string `json:"thumb,omitempty"`
	Dur   int    `json:"dur,omitempty"`
}

type Season struct {
	N        int       `json:"n"`
	Title    string    `json:"title"`
	Episodes []Episode `json:"episodes"`
}

type Video struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Thumb       string   `json:"thumb"`
	Orient      string   `json:"orient"` // v | h
	Banner      string   `json:"banner,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Year        int      `json:"year,omitempty"`
	Type        string   `json:"type"` // movie | series | live | video
	Scope       string   `json:"scope"`
	Tab         string   `json:"tab,omitempty"`
	Sections    []string `json:"sections,omitempty"`
	URL         string   `json:"url,omitempty"`
	Parts       []Part   `json:"parts,omitempty"`
	Seasons     []Season `json:"seasons,omitempty"`
	Quality     string   `json:"quality,omitempty"`
	Language    string   `json:"language,omitempty"`
	Rating      float64  `json:"rating,omitempty"`
	Dur         int      `json:"dur,omitempty"`
	Enabled     bool     `json:"enabled"`
	Plays       int64    `json:"plays,omitempty"`
	Downloads   int64    `json:"downloads,omitempty"`
	Views       int64    `json:"views,omitempty"`
	AddedBy     string   `json:"addedBy,omitempty"`
	Created     int64    `json:"created"`
	Updated     int64    `json:"updated"`
}

type EarnSess struct {
	ID      string `json:"id"`
	Dev     string `json:"dev"`
	Created int64  `json:"created"`
	Exp     int64  `json:"exp"`
	Status  string `json:"status"` // created | bound | verified | failed | expired
	Tok     string `json:"tok"`
	Ck      string `json:"ck,omitempty"`
	BFP     string `json:"bfp,omitempty"`
	IP      string `json:"ip"`
	BIP     string `json:"bip,omitempty"`
	UA      string `json:"ua,omitempty"`
	Bound   int64  `json:"bound,omitempty"`
	Done    int64  `json:"done,omitempty"`
	Prov    string `json:"prov,omitempty"`
	Reward  int64  `json:"reward"`
	Min     int    `json:"min"`
	Result  string `json:"result,omitempty"`
	URL     string `json:"url,omitempty"`
}

type Order struct {
	ID       string `json:"id"`
	Dev      string `json:"dev"`
	Plan     string `json:"plan"`
	PlanName string `json:"planName"`
	Amount   int64  `json:"amount"`
	Credits  int64  `json:"credits"`
	UPI      string `json:"upi"`
	UPIName  string `json:"upiName"`
	UPIAcct  string `json:"upiAcct"`
	Chat     string `json:"chat,omitempty"`
	Status   string `json:"status"` // awaiting | submitted | approved | failed | expired
	Created  int64  `json:"created"`
	Exp      int64  `json:"exp"`
	Shot     bool   `json:"shot,omitempty"`
	ShotAt   int64  `json:"shotAt,omitempty"`
	Decided  int64  `json:"decided,omitempty"`
	By       string `json:"by,omitempty"`
	Reason   string `json:"reason,omitempty"`
	IP       string `json:"ip,omitempty"`
}
