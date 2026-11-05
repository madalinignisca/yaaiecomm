package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/forgecommerce/api/internal/middleware"
	"github.com/forgecommerce/api/internal/services/product"
	"github.com/forgecommerce/api/internal/services/revision"
	"github.com/forgecommerce/api/templates/admin"
)

// RevisionHandler handles admin product revision history endpoints.
type RevisionHandler struct {
	products  *product.Service
	revisions *revision.Service
	logger    *slog.Logger
}

// NewRevisionHandler creates a new revision handler.
func NewRevisionHandler(products *product.Service, revisions *revision.Service, logger *slog.Logger) *RevisionHandler {
	return &RevisionHandler{
		products:  products,
		revisions: revisions,
		logger:    logger,
	}
}

// RegisterRoutes registers product revision admin routes on the given mux.
func (h *RevisionHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/products/{id}/revisions", h.ShowRevisions)
	mux.HandleFunc("GET /admin/products/{id}/revisions/{revision}", h.ViewRevision)
}

// ShowRevisions handles GET /admin/products/{id}/revisions.
func (h *RevisionHandler) ShowRevisions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	csrfToken := middleware.CSRFToken(r)

	productID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Invalid product ID", http.StatusBadRequest)
		return
	}

	p, err := h.products.Get(ctx, productID)
	if err != nil {
		if errors.Is(err, product.ErrNotFound) {
			http.Error(w, "Product not found", http.StatusNotFound)
			return
		}
		h.logger.Error("failed to get product", "error", err, "product_id", productID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	revisions, total, err := h.revisions.ListRevisions(ctx, productID, 1, 50)
	if err != nil {
		h.logger.Error("failed to list revisions", "error", err, "product_id", productID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	items := make([]admin.ProductRevisionItem, 0, len(revisions))
	for _, rev := range revisions {
		items = append(items, admin.ProductRevisionItem{
			ID:            rev.ID.String(),
			Revision:      rev.Revision,
			ChangeSummary: rev.ChangeSummary,
			CreatedByName: rev.CreatedByName,
			CreatedAt:     rev.CreatedAt,
		})
	}

	data := admin.ProductRevisionsData{
		ProductID:   productID.String(),
		ProductName: p.Name,
		Revisions:   items,
		TotalCount:  total,
		CSRFToken:   csrfToken,
	}

	admin.ProductRevisionsPage(data).Render(ctx, w)
}

// ViewRevision handles GET /admin/products/{id}/revisions/{revision}.
func (h *RevisionHandler) ViewRevision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	csrfToken := middleware.CSRFToken(r)

	productID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Invalid product ID", http.StatusBadRequest)
		return
	}

	revNum, err := strconv.Atoi(r.PathValue("revision"))
	if err != nil || revNum < 1 {
		http.Error(w, "Invalid revision number", http.StatusBadRequest)
		return
	}

	p, err := h.products.Get(ctx, productID)
	if err != nil {
		if errors.Is(err, product.ErrNotFound) {
			http.Error(w, "Product not found", http.StatusNotFound)
			return
		}
		h.logger.Error("failed to get product", "error", err, "product_id", productID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Get the specific revision.
	rev, err := h.revisions.GetRevision(ctx, productID, int32(revNum))
	if err != nil {
		if errors.Is(err, revision.ErrRevisionNotFound) {
			http.Error(w, "Revision not found", http.StatusNotFound)
			return
		}
		h.logger.Error("failed to get revision", "error", err, "product_id", productID, "revision", revNum)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Pretty-print the snapshot JSON.
	var prettyJSON bytes.Buffer
	if err := json.Indent(&prettyJSON, rev.Snapshot, "", "  "); err != nil {
		prettyJSON.Write(rev.Snapshot) // fallback to raw
	}

	// Also get the revision list for the page.
	revisions, total, err := h.revisions.ListRevisions(ctx, productID, 1, 50)
	if err != nil {
		h.logger.Error("failed to list revisions", "error", err, "product_id", productID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	items := make([]admin.ProductRevisionItem, 0, len(revisions))
	var createdByName string
	for _, r := range revisions {
		items = append(items, admin.ProductRevisionItem{
			ID:            r.ID.String(),
			Revision:      r.Revision,
			ChangeSummary: r.ChangeSummary,
			CreatedByName: r.CreatedByName,
			CreatedAt:     r.CreatedAt,
		})
		if r.Revision == int32(revNum) {
			createdByName = r.CreatedByName
		}
	}

	data := admin.ProductRevisionsData{
		ProductID:   productID.String(),
		ProductName: p.Name,
		Revisions:   items,
		TotalCount:  total,
		CSRFToken:   csrfToken,
		ViewRevision: &admin.ProductRevisionDetail{
			Revision:      rev.Revision,
			ChangeSummary: rev.ChangeSummary,
			CreatedByName: createdByName,
			CreatedAt:     rev.CreatedAt,
			SnapshotJSON:  prettyJSON.String(),
		},
	}

	admin.ProductRevisionsPage(data).Render(ctx, w)
}
