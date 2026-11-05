package revision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	db "github.com/forgecommerce/api/internal/database/gen"
)

var (
	// ErrProductNotFound is returned when the product doesn't exist.
	ErrProductNotFound = errors.New("product not found")

	// ErrRevisionNotFound is returned when a specific revision doesn't exist.
	ErrRevisionNotFound = errors.New("revision not found")
)

// Service provides business logic for product revision history.
type Service struct {
	queries *db.Queries
	pool    *pgxpool.Pool
	logger  *slog.Logger
}

// NewService creates a new revision service.
func NewService(pool *pgxpool.Pool, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		queries: db.New(pool),
		pool:    pool,
		logger:  logger,
	}
}

// --- Snapshot types ---

// Snapshot represents the full state of a product at a point in time.
type Snapshot struct {
	Product      ProductSnapshot      `json:"product"`
	Variants     []VariantSnapshot    `json:"variants"`
	Attributes   []AttributeSnapshot  `json:"attributes"`
	BOM          []BOMEntrySnapshot   `json:"bom"`
	Images       []ImageSnapshot      `json:"images"`
	Categories   []CategorySnapshot   `json:"categories"`
	VATOverrides []VATOverrideSnapshot `json:"vat_overrides"`
}

// ProductSnapshot captures core product fields.
type ProductSnapshot struct {
	ID                      string          `json:"id"`
	Name                    string          `json:"name"`
	Slug                    string          `json:"slug"`
	Description             *string         `json:"description,omitempty"`
	ShortDescription        *string         `json:"short_description,omitempty"`
	Status                  string          `json:"status"`
	SkuPrefix               *string         `json:"sku_prefix,omitempty"`
	BasePrice               string          `json:"base_price"`
	CompareAtPrice          string          `json:"compare_at_price,omitempty"`
	VatCategoryID           string          `json:"vat_category_id,omitempty"`
	BaseWeightGrams         int32           `json:"base_weight_grams"`
	BaseDimensionsMm        json.RawMessage `json:"base_dimensions_mm,omitempty"`
	ShippingExtraFeePerUnit string          `json:"shipping_extra_fee_per_unit,omitempty"`
	HasVariants             bool            `json:"has_variants"`
	SeoTitle                *string         `json:"seo_title,omitempty"`
	SeoDescription          *string         `json:"seo_description,omitempty"`
	Metadata                json.RawMessage `json:"metadata,omitempty"`
}

// VariantSnapshot captures a product variant and its selected options.
type VariantSnapshot struct {
	ID                string          `json:"id"`
	SKU               string          `json:"sku"`
	Price             string          `json:"price,omitempty"`
	CompareAtPrice    string          `json:"compare_at_price,omitempty"`
	WeightGrams       *int32          `json:"weight_grams,omitempty"`
	DimensionsMm      json.RawMessage `json:"dimensions_mm,omitempty"`
	StockQuantity     int32           `json:"stock_quantity"`
	LowStockThreshold int32           `json:"low_stock_threshold"`
	Barcode           *string         `json:"barcode,omitempty"`
	IsActive          bool            `json:"is_active"`
	Position          int32           `json:"position"`
	Options           []VariantOptionSnapshot `json:"options,omitempty"`
}

// VariantOptionSnapshot captures which attribute option a variant uses.
type VariantOptionSnapshot struct {
	AttributeName string `json:"attribute_name"`
	OptionValue   string `json:"option_value"`
	DisplayValue  string `json:"display_value"`
}

// AttributeSnapshot captures a product attribute and its options.
type AttributeSnapshot struct {
	ID              string                    `json:"id"`
	Name            string                    `json:"name"`
	DisplayName     string                    `json:"display_name"`
	AttributeType   string                    `json:"attribute_type"`
	Position        int32                     `json:"position"`
	AffectsPricing  bool                      `json:"affects_pricing"`
	AffectsShipping bool                      `json:"affects_shipping"`
	Options         []AttributeOptionSnapshot `json:"options"`
}

// AttributeOptionSnapshot captures an attribute option.
type AttributeOptionSnapshot struct {
	ID                  string  `json:"id"`
	Value               string  `json:"value"`
	DisplayValue        string  `json:"display_value"`
	ColorHex            *string `json:"color_hex,omitempty"`
	PriceModifier       string  `json:"price_modifier,omitempty"`
	WeightModifierGrams *int32  `json:"weight_modifier_grams,omitempty"`
	Position            int32   `json:"position"`
	IsActive            bool    `json:"is_active"`
}

// BOMEntrySnapshot captures a product BOM entry.
type BOMEntrySnapshot struct {
	RawMaterialID   string `json:"raw_material_id"`
	MaterialName    string `json:"material_name"`
	MaterialSKU     string `json:"material_sku"`
	Quantity        string `json:"quantity"`
	UnitOfMeasure   string `json:"unit_of_measure"`
	IsRequired      bool   `json:"is_required"`
	Notes           *string `json:"notes,omitempty"`
}

// ImageSnapshot captures a product image.
type ImageSnapshot struct {
	ID        string  `json:"id"`
	URL       string  `json:"url"`
	AltText   *string `json:"alt_text,omitempty"`
	Position  int32   `json:"position"`
	IsPrimary bool    `json:"is_primary"`
	VariantID string  `json:"variant_id,omitempty"`
	OptionID  string  `json:"option_id,omitempty"`
}

// CategorySnapshot captures a linked category.
type CategorySnapshot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// VATOverrideSnapshot captures a per-country VAT override.
type VATOverrideSnapshot struct {
	CountryCode         string  `json:"country_code"`
	CountryName         string  `json:"country_name"`
	VatCategoryName     string  `json:"vat_category_name"`
	VatCategoryDisplay  string  `json:"vat_category_display"`
	Notes               *string `json:"notes,omitempty"`
}

// --- Public methods ---

// SaveSnapshot captures the full product state and stores it as a new revision.
func (s *Service) SaveSnapshot(ctx context.Context, productID uuid.UUID, adminUserID *uuid.UUID, changeSummary string) (db.ProductRevision, error) {
	// Build the snapshot from all related tables.
	snapshot, err := s.buildSnapshot(ctx, productID)
	if err != nil {
		return db.ProductRevision{}, fmt.Errorf("building snapshot for product %s: %w", productID, err)
	}

	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		return db.ProductRevision{}, fmt.Errorf("marshalling snapshot: %w", err)
	}

	var createdBy pgtype.UUID
	if adminUserID != nil {
		createdBy = pgtype.UUID{Bytes: *adminUserID, Valid: true}
	}

	// Atomic insert: revision number is derived from MAX(revision)+1 in a single
	// statement, eliminating the race condition of a separate SELECT + INSERT.
	rev, err := s.queries.CreateProductRevisionAtomic(ctx, db.CreateProductRevisionAtomicParams{
		ProductID:     productID,
		Snapshot:      snapshotJSON,
		ChangeSummary: changeSummary,
		CreatedBy:     createdBy,
	})
	if err != nil {
		return db.ProductRevision{}, fmt.Errorf("creating revision for product %s: %w", productID, err)
	}

	s.logger.Info("product revision saved",
		"product_id", productID,
		"revision", rev.Revision,
		"change_summary", changeSummary,
	)

	return rev, nil
}

// LogPriceChange records a price change for Omnibus Directive compliance.
func (s *Service) LogPriceChange(ctx context.Context, productID uuid.UUID, variantID *uuid.UUID, price pgtype.Numeric) error {
	var vid pgtype.UUID
	if variantID != nil {
		vid = pgtype.UUID{Bytes: *variantID, Valid: true}
	}

	err := s.queries.LogProductPrice(ctx, db.LogProductPriceParams{
		ProductID: productID,
		VariantID: vid,
		Price:     price,
	})
	if err != nil {
		return fmt.Errorf("logging price change: %w", err)
	}
	return nil
}

// GetRevision returns a specific product revision.
func (s *Service) GetRevision(ctx context.Context, productID uuid.UUID, revisionNum int32) (db.ProductRevision, error) {
	rev, err := s.queries.GetProductRevision(ctx, db.GetProductRevisionParams{
		ProductID: productID,
		Revision:  revisionNum,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.ProductRevision{}, ErrRevisionNotFound
		}
		return db.ProductRevision{}, fmt.Errorf("getting revision %d for product %s: %w", revisionNum, productID, err)
	}
	return rev, nil
}

// ListRevisions returns paginated revisions for a product.
func (s *Service) ListRevisions(ctx context.Context, productID uuid.UUID, page, pageSize int) ([]db.ListProductRevisionsRow, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}

	total, err := s.queries.CountProductRevisions(ctx, productID)
	if err != nil {
		return nil, 0, fmt.Errorf("counting revisions: %w", err)
	}

	offset := (page - 1) * pageSize
	revisions, err := s.queries.ListProductRevisions(ctx, db.ListProductRevisionsParams{
		ProductID: productID,
		Limit:     int32(pageSize),
		Offset:    int32(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing revisions: %w", err)
	}

	return revisions, total, nil
}

// GetLowestProductPrice returns the lowest product base price in the given number of days.
func (s *Service) GetLowestProductPrice(ctx context.Context, productID uuid.UUID, days int) (pgtype.Numeric, error) {
	since := time.Now().UTC().AddDate(0, 0, -days)
	return s.queries.GetLowestProductPriceInPeriod(ctx, db.GetLowestProductPriceInPeriodParams{
		ProductID:  productID,
		RecordedAt: since,
	})
}

// GetLowestVariantPrice returns the lowest variant price in the given number of days.
func (s *Service) GetLowestVariantPrice(ctx context.Context, variantID uuid.UUID, days int) (pgtype.Numeric, error) {
	since := time.Now().UTC().AddDate(0, 0, -days)
	return s.queries.GetLowestVariantPriceInPeriod(ctx, db.GetLowestVariantPriceInPeriodParams{
		VariantID:  pgtype.UUID{Bytes: variantID, Valid: true},
		RecordedAt: since,
	})
}

// --- Internal helpers ---

// buildSnapshot gathers all product-related data into a single Snapshot struct.
func (s *Service) buildSnapshot(ctx context.Context, productID uuid.UUID) (*Snapshot, error) {
	// Fetch the product itself.
	p, err := s.queries.GetProduct(ctx, productID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProductNotFound
		}
		return nil, fmt.Errorf("getting product: %w", err)
	}

	snapshot := &Snapshot{
		Product: productToSnapshot(p),
	}

	// Fetch variants with their options.
	variants, err := s.queries.ListProductVariants(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("listing variants: %w", err)
	}
	for _, v := range variants {
		vs := variantToSnapshot(v)

		opts, err := s.queries.ListVariantOptions(ctx, v.ID)
		if err != nil {
			return nil, fmt.Errorf("listing options for variant %s: %w", v.ID, err)
		}
		for _, o := range opts {
			vs.Options = append(vs.Options, VariantOptionSnapshot{
				AttributeName: o.AttributeName,
				OptionValue:   o.OptionValue,
				DisplayValue:  o.OptionDisplayValue,
			})
		}
		snapshot.Variants = append(snapshot.Variants, vs)
	}

	// Fetch attributes with their options.
	attrs, err := s.queries.ListProductAttributes(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("listing attributes: %w", err)
	}
	for _, a := range attrs {
		as := AttributeSnapshot{
			ID:              a.ID.String(),
			Name:            a.Name,
			DisplayName:     a.DisplayName,
			AttributeType:   a.AttributeType,
			Position:        a.Position,
			AffectsPricing:  a.AffectsPricing,
			AffectsShipping: a.AffectsShipping,
		}
		options, err := s.queries.ListAttributeOptions(ctx, a.ID)
		if err != nil {
			return nil, fmt.Errorf("listing options for attribute %s: %w", a.ID, err)
		}
		for _, o := range options {
			as.Options = append(as.Options, AttributeOptionSnapshot{
				ID:                  o.ID.String(),
				Value:               o.Value,
				DisplayValue:        o.DisplayValue,
				ColorHex:            o.ColorHex,
				PriceModifier:       numericToString(o.PriceModifier),
				WeightModifierGrams: o.WeightModifierGrams,
				Position:            o.Position,
				IsActive:            o.IsActive,
			})
		}
		snapshot.Attributes = append(snapshot.Attributes, as)
	}

	// Fetch BOM entries.
	bomEntries, err := s.queries.ListProductBOMEntries(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("listing BOM entries: %w", err)
	}
	for _, b := range bomEntries {
		snapshot.BOM = append(snapshot.BOM, BOMEntrySnapshot{
			RawMaterialID: b.RawMaterialID.String(),
			MaterialName:  b.MaterialName,
			MaterialSKU:   b.MaterialSku,
			Quantity:      numericToString(b.Quantity),
			UnitOfMeasure: b.UnitOfMeasure,
			IsRequired:    b.IsRequired,
			Notes:         b.Notes,
		})
	}

	// Fetch images.
	images, err := s.queries.ListProductImagesByProduct(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("listing images: %w", err)
	}
	for _, img := range images {
		is := ImageSnapshot{
			ID:        img.ID.String(),
			URL:       img.Url,
			AltText:   img.AltText,
			Position:  img.Position,
			IsPrimary: img.IsPrimary,
		}
		if img.VariantID.Valid {
			id := uuid.UUID(img.VariantID.Bytes)
			is.VariantID = id.String()
		}
		if img.OptionID.Valid {
			id := uuid.UUID(img.OptionID.Bytes)
			is.OptionID = id.String()
		}
		snapshot.Images = append(snapshot.Images, is)
	}

	// Fetch categories.
	categories, err := s.queries.ListProductCategories(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("listing categories: %w", err)
	}
	for _, c := range categories {
		snapshot.Categories = append(snapshot.Categories, CategorySnapshot{
			ID:   c.ID.String(),
			Name: c.Name,
			Slug: c.Slug,
		})
	}

	// Fetch VAT overrides.
	vatOverrides, err := s.queries.ListProductVATOverrides(ctx, productID)
	if err != nil {
		return nil, fmt.Errorf("listing VAT overrides: %w", err)
	}
	for _, vo := range vatOverrides {
		snapshot.VATOverrides = append(snapshot.VATOverrides, VATOverrideSnapshot{
			CountryCode:        vo.CountryCode,
			CountryName:        vo.CountryName,
			VatCategoryName:    vo.CategoryName,
			VatCategoryDisplay: vo.CategoryDisplayName,
			Notes:              vo.Notes,
		})
	}

	return snapshot, nil
}

// productToSnapshot converts a db.Product to a ProductSnapshot.
func productToSnapshot(p db.Product) ProductSnapshot {
	ps := ProductSnapshot{
		ID:              p.ID.String(),
		Name:            p.Name,
		Slug:            p.Slug,
		Description:     p.Description,
		ShortDescription: p.ShortDescription,
		Status:          p.Status,
		SkuPrefix:       p.SkuPrefix,
		BasePrice:       numericToString(p.BasePrice),
		CompareAtPrice:  numericToString(p.CompareAtPrice),
		BaseWeightGrams: p.BaseWeightGrams,
		HasVariants:     p.HasVariants,
		SeoTitle:        p.SeoTitle,
		SeoDescription:  p.SeoDescription,
	}
	if p.VatCategoryID.Valid {
		id := uuid.UUID(p.VatCategoryID.Bytes)
		ps.VatCategoryID = id.String()
	}
	if p.ShippingExtraFeePerUnit.Valid {
		ps.ShippingExtraFeePerUnit = numericToString(p.ShippingExtraFeePerUnit)
	}
	if len(p.BaseDimensionsMm) > 0 && string(p.BaseDimensionsMm) != "null" {
		ps.BaseDimensionsMm = p.BaseDimensionsMm
	}
	if len(p.Metadata) > 0 && string(p.Metadata) != "{}" && string(p.Metadata) != "null" {
		ps.Metadata = p.Metadata
	}
	return ps
}

// variantToSnapshot converts a db.ProductVariant to a VariantSnapshot.
func variantToSnapshot(v db.ProductVariant) VariantSnapshot {
	vs := VariantSnapshot{
		ID:                v.ID.String(),
		SKU:               v.Sku,
		Price:             numericToString(v.Price),
		CompareAtPrice:    numericToString(v.CompareAtPrice),
		WeightGrams:       v.WeightGrams,
		StockQuantity:     v.StockQuantity,
		LowStockThreshold: v.LowStockThreshold,
		Barcode:           v.Barcode,
		IsActive:          v.IsActive,
		Position:          v.Position,
	}
	if len(v.DimensionsMm) > 0 && string(v.DimensionsMm) != "null" {
		vs.DimensionsMm = v.DimensionsMm
	}
	return vs
}

// numericToString converts a pgtype.Numeric to its exact string representation
// using shopspring/decimal to avoid floating-point precision loss.
func numericToString(n pgtype.Numeric) string {
	if !n.Valid || n.Int == nil {
		return ""
	}
	d := decimal.NewFromBigInt(n.Int, n.Exp)
	return d.StringFixed(2)
}
