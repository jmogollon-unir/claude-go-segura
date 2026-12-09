// Package mail define el envío de correo. En este proyecto los mensajes solo se
// guardan en memoria.
package mail

import (
	"context"
	"slices"
	"sync"
)

// Message es un correo saliente.
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender envía correos.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// maxStored limita la memoria que puede consumir el buzón.
const maxStored = 1000

// Memory es un Sender que conserva los últimos mensajes en memoria.
type Memory struct {
	mu       sync.Mutex
	messages []Message
}

// Send guarda el mensaje.
func (m *Memory) Send(_ context.Context, msg Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.messages) == maxStored {
		m.messages = m.messages[1:]
	}
	m.messages = append(m.messages, msg)
	return nil
}

// Messages devuelve una copia de los mensajes guardados.
func (m *Memory) Messages() []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.messages)
}
