package model

import (
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

type AppActivityApp struct {
	ID     vo.Id           `json:"id"`
	Name   string          `json:"name"`
	Source activity.Source `json:"source"` // "app" | "token"
}

// GetAppActivityListRequest comes from the query parameters appId and cursor.
type GetAppActivityListRequest struct {
	AppID  string
	Cursor string
}

type GetAppActivityListResult struct {
	Items      []AppActivityItem `json:"items"`
	Apps       []AppActivityApp  `json:"apps"`
	Timezone   string            `json:"timezone"`
	NextCursor *string           `json:"nextCursor"`
}

type AppActivityItem struct {
	Type     string             `json:"type"` // "write" | "reads"
	ClientID string             `json:"clientId"`
	AppName  string             `json:"appName"`
	Source   string             `json:"source"` // "app" | "token"
	Subject  string             `json:"subject"`
	Verb     string             `json:"verb"`
	Day      string             `json:"day"`     // the viewer's day, YYYY-MM-DD
	At       string             `json:"at"`      // the viewer's wall time of the write, or of the last read
	Outcome  *string            `json:"outcome"` // writes only
	Count    int                `json:"count"`
	Counts   *AppActivityCounts `json:"counts"` // reads only
	Link     *AppActivityLink   `json:"link"`
}

type AppActivityCounts struct {
	OK      int `json:"ok"`
	Refused int `json:"refused"`
	Failed  int `json:"failed"`
}

// AppActivityLink is only {"account", id} today.
type AppActivityLink struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}
