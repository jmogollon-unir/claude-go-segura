package models

import (
	"strings"
	"time"
)

// Priority es la urgencia de un ticket.
type Priority string

// Status es la fase en la que está un ticket.
type Status string

const (
	PriorityLow    Priority = "low"
	PriorityMedium Priority = "medium"
	PriorityHigh   Priority = "high"
	PriorityUrgent Priority = "urgent"

	StatusOpen       Status = "open"
	StatusInProgress Status = "in_progress"
	StatusOnHold     Status = "on_hold"
	StatusResolved   Status = "resolved"
	StatusClosed     Status = "closed"
)

// Priorities y Statuses enumeran los valores válidos en su orden natural.
var (
	Priorities = []Priority{PriorityLow, PriorityMedium, PriorityHigh, PriorityUrgent}
	Statuses   = []Status{StatusOpen, StatusInProgress, StatusOnHold, StatusResolved, StatusClosed}
)

// Ticket es una incidencia de soporte de una organización.
type Ticket struct {
	ID             int64      `json:"id"`
	OrganizationID int64      `json:"organization_id"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Priority       Priority   `json:"priority"`
	Status         Status     `json:"status"`
	Category       string     `json:"category"`
	Tags           []string   `json:"tags"`
	CreatorID      int64      `json:"creator_id"`
	AssigneeID     *int64     `json:"assignee_id"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ClosedAt       *time.Time `json:"closed_at"` // nil si no está cerrado
}

// SearchText es el texto sobre el que busca el listado.
func (t Ticket) SearchText() string {
	return strings.ToLower(t.Title + "\n" + t.Description)
}

// AgentSummary resume la actividad de un agente en un periodo.
type AgentSummary struct {
	AgentID *int64 `json:"agent_id"` // nil agrupa los tickets sin asignar
	Agent   string `json:"agent"`
	Opened  int    `json:"opened"`
	Closed  int    `json:"closed"`
}
