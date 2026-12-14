// Package push wakes the Android app through Firebase Cloud Messaging (HTTP v1).
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/oauth2/google"
)

// ErrUnregistered: the app was uninstalled or its token replaced. The device should be forgotten.
var ErrUnregistered = errors.New("push: device no longer registered")

// Sender delivers a data message to one device.
type Sender interface {
	Send(ctx context.Context, token string, data map[string]string, ttl time.Duration) error
}

// FCM is the Sender for Firebase.
type FCM struct {
	URL    string // messages:send of the project
	Client *http.Client
}

// NewFCM reads the service account file of the Firebase project.
func NewFCM(credentialsFile string) (*FCM, error) {
	raw, err := os.ReadFile(credentialsFile)
	if err != nil {
		return nil, err
	}
	var account struct {
		ProjectID string `json:"project_id"`
	}
	if err := json.Unmarshal(raw, &account); err != nil || account.ProjectID == "" {
		return nil, errors.New("push: not a Firebase service account file")
	}
	cfg, err := google.JWTConfigFromJSON(raw, "https://www.googleapis.com/auth/firebase.messaging")
	if err != nil {
		return nil, errors.New("push: invalid service account key")
	}
	return &FCM{
		URL:    "https://fcm.googleapis.com/v1/projects/" + account.ProjectID + "/messages:send",
		Client: cfg.Client(context.Background()),
	}, nil
}

// Send uses high priority, the only one that wakes a sleeping phone, and drops the message
// after ttl: a ring that arrives late is worse than none.
func (f *FCM) Send(ctx context.Context, token string, data map[string]string, ttl time.Duration) error {
	body, err := json.Marshal(map[string]any{"message": map[string]any{
		"token": token, "data": data,
		"android": map[string]any{"priority": "HIGH", "ttl": fmt.Sprintf("%ds", int(ttl.Seconds()))},
	}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var out struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out)
	for _, d := range out.Error.Details {
		if d.ErrorCode == "UNREGISTERED" {
			return ErrUnregistered
		}
	}
	return fmt.Errorf("push: FCM answered %d %s", resp.StatusCode, out.Error.Status)
}
