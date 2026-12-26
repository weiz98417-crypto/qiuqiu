package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gorilla/websocket"
)

func (writer *wsWriter) SendJSONContext(ctx context.Context, message interface{}) error {
	encoded, err := json.Marshal(message)
	if err != nil {
		return err
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	writer.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return writer.conn.WriteMessage(websocket.TextMessage, encoded)
}

func (writer *wsWriter) SendAudioContext(ctx context.Context, metadata interface{}, data []byte) error {
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	writer.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := writer.conn.WriteMessage(websocket.TextMessage, encoded); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	writer.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return writer.conn.WriteMessage(websocket.BinaryMessage, data)
}
