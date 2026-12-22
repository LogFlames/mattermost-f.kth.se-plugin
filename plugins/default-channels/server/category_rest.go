package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

// REST provides category deletion and administrative channel enumeration.
// Sessions expire after a crash and are explicitly revoked after processing.
type categoryREST struct {
	plugin  *Plugin
	client  *model.Client4
	session *model.Session
}

func (r *categoryREST) close() {
	if r.session != nil {
		if err := r.plugin.API.RevokeSession(r.session.Id); err != nil {
			r.plugin.reportError("Revoke category bot session failed", "error", err)
		}
		r.session = nil
		r.client = nil
	}
}

func (r *categoryREST) ensureSession() error {
	if r.session == nil || r.session.ExpiresAt < time.Now().Add(time.Minute).UnixMilli() {
		r.close()
		siteURL, err := r.plugin.categorySiteURL()
		if err != nil {
			return err
		}
		user, appErr := r.plugin.API.GetUser(r.plugin.pluginBot.UserId)
		if appErr != nil {
			return appErr
		}
		if user == nil {
			return errors.New("category bot lookup returned no user")
		}
		session := &model.Session{UserId: user.Id, Roles: user.GetRawRoles(), ExpiresAt: time.Now().Add(10 * time.Minute).UnixMilli()}
		session.AddProp(model.SessionPropIsBot, model.SessionPropIsBotValue)
		r.session, appErr = r.plugin.API.CreateSession(session)
		if appErr != nil {
			return appErr
		}
		if r.session == nil || r.session.Token == "" {
			r.close()
			return errors.New("category bot session creation returned no token")
		}
		r.client = model.NewAPIv4Client(siteURL)
		r.client.SetToken(r.session.Token)
		r.client.HTTPClient = &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return nil
}

func (r *categoryREST) deleteCategory(ctx context.Context, userID, teamID, categoryID string) (bool, error) {
	if err := r.ensureSession(); err != nil {
		return false, err
	}
	_, err := r.client.DeleteSidebarCategoryForTeamForUser(ctx, userID, teamID, categoryID)
	var appErr *model.AppError
	if errors.As(err, &appErr) && appErr.StatusCode == http.StatusNotFound {
		return false, nil // A concurrent user action may already have deleted it.
	}
	return err == nil, err
}
