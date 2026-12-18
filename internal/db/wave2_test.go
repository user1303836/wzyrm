package db

import (
	"errors"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestSavedViewSemanticMode(t *testing.T) {
	ctx := t.Context()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	created, ev, err := d.CreateSavedView(ctx, CreateSavedViewInput{
		Name:  "Semantic Notes",
		Query: "in:#notes",
		ViewState: &model.SavedViewState{
			ViewMode:   "semantic",
			TypeFilter: "note",
		},
	}, "local-owner")
	if err != nil {
		t.Fatalf("CreateSavedView(semantic): %v", err)
	}
	if ev == nil || ev.Type != "views.updated" {
		t.Fatalf("expected views.updated event, got %+v", ev)
	}
	if created.ViewState == nil || created.ViewState.ViewMode != "semantic" {
		t.Fatalf("expected semantic view_mode, got %+v", created.ViewState)
	}

	views, err := d.ListSavedViews(ctx)
	if err != nil {
		t.Fatalf("ListSavedViews: %v", err)
	}
	if len(views) != 1 || views[0].ViewState == nil || views[0].ViewState.ViewMode != "semantic" {
		t.Fatalf("unexpected listed views: %+v", views)
	}

	updated, _, err := d.UpdateSavedView(ctx, created.ID, UpdateSavedViewInput{
		ViewState: &model.SavedViewState{
			ViewMode: "grid",
		},
	}, "local-owner")
	if err != nil {
		t.Fatalf("UpdateSavedView(grid): %v", err)
	}
	if updated.ViewState == nil || updated.ViewState.ViewMode != "grid" {
		t.Fatalf("expected grid view_mode after update, got %+v", updated.ViewState)
	}

	updated, _, err = d.UpdateSavedView(ctx, created.ID, UpdateSavedViewInput{
		ViewState: &model.SavedViewState{
			ViewMode: "semantic",
		},
	}, "local-owner")
	if err != nil {
		t.Fatalf("UpdateSavedView(semantic): %v", err)
	}
	if updated.ViewState == nil || updated.ViewState.ViewMode != "semantic" {
		t.Fatalf("expected semantic view_mode after second update, got %+v", updated.ViewState)
	}

	_, _, err = d.CreateSavedView(ctx, CreateSavedViewInput{
		Name:  "Invalid",
		Query: "in:#notes",
		ViewState: &model.SavedViewState{
			ViewMode: "freeform",
		},
	}, "local-owner")
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid view_mode, got %v", err)
	}
}
