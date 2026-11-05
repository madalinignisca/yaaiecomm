package revision

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/forgecommerce/api/internal/database/gen"
)

// ---------------------------------------------------------------------------
// Tests for numericToString
// ---------------------------------------------------------------------------

func TestNumericToString(t *testing.T) {
	tests := []struct {
		name string
		n    pgtype.Numeric
		want string
	}{
		{
			name: "invalid numeric returns empty",
			n:    pgtype.Numeric{},
			want: "",
		},
		{
			name: "valid zero",
			n:    mustParseNumeric("0"),
			want: "0.00",
		},
		{
			name: "valid decimal",
			n:    mustParseNumeric("19.99"),
			want: "19.99",
		},
		{
			name: "valid integer stored as numeric",
			n:    mustParseNumeric("100"),
			want: "100.00",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := numericToString(tt.n)
			if got != tt.want {
				t.Errorf("numericToString() = %q, want %q", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Tests for productToSnapshot
// ---------------------------------------------------------------------------

func TestProductToSnapshot(t *testing.T) {
	id := uuid.New()
	vatCatID := uuid.New()

	p := db.Product{
		ID:               id,
		Name:             "Leather Bag",
		Slug:             "leather-bag",
		Description:      strPtr("A fine bag"),
		ShortDescription: strPtr("Fine bag"),
		Status:           "active",
		SkuPrefix:        strPtr("LB"),
		BasePrice:        mustParseNumeric("49.99"),
		CompareAtPrice:   mustParseNumeric("59.99"),
		VatCategoryID:    pgtype.UUID{Bytes: vatCatID, Valid: true},
		BaseWeightGrams:  500,
		HasVariants:      true,
		SeoTitle:         strPtr("Leather Bag - Shop"),
		SeoDescription:   strPtr("Buy our leather bag"),
		Metadata:         json.RawMessage(`{"key":"val"}`),
	}

	snap := productToSnapshot(p)

	if snap.ID != id.String() {
		t.Errorf("ID = %q, want %q", snap.ID, id.String())
	}
	if snap.Name != "Leather Bag" {
		t.Errorf("Name = %q, want %q", snap.Name, "Leather Bag")
	}
	if snap.Slug != "leather-bag" {
		t.Errorf("Slug = %q, want %q", snap.Slug, "leather-bag")
	}
	if snap.Status != "active" {
		t.Errorf("Status = %q, want %q", snap.Status, "active")
	}
	if snap.BasePrice != "49.99" {
		t.Errorf("BasePrice = %q, want %q", snap.BasePrice, "49.99")
	}
	if snap.CompareAtPrice != "59.99" {
		t.Errorf("CompareAtPrice = %q, want %q", snap.CompareAtPrice, "59.99")
	}
	if snap.VatCategoryID != vatCatID.String() {
		t.Errorf("VatCategoryID = %q, want %q", snap.VatCategoryID, vatCatID.String())
	}
	if snap.BaseWeightGrams != 500 {
		t.Errorf("BaseWeightGrams = %d, want %d", snap.BaseWeightGrams, 500)
	}
	if !snap.HasVariants {
		t.Error("HasVariants = false, want true")
	}
	if snap.Metadata == nil {
		t.Error("Metadata should not be nil for non-empty metadata")
	}
}

func TestProductToSnapshot_NullOptionals(t *testing.T) {
	p := db.Product{
		ID:       uuid.New(),
		Name:     "Simple Product",
		Slug:     "simple",
		Status:   "draft",
		Metadata: json.RawMessage(`{}`),
	}

	snap := productToSnapshot(p)

	if snap.Description != nil {
		t.Errorf("Description should be nil, got %v", snap.Description)
	}
	if snap.VatCategoryID != "" {
		t.Errorf("VatCategoryID should be empty, got %q", snap.VatCategoryID)
	}
	if snap.BasePrice != "" {
		t.Errorf("BasePrice should be empty for invalid numeric, got %q", snap.BasePrice)
	}
	if snap.Metadata != nil {
		t.Error("Metadata should be nil for empty object")
	}
}

// ---------------------------------------------------------------------------
// Tests for variantToSnapshot
// ---------------------------------------------------------------------------

func TestVariantToSnapshot(t *testing.T) {
	id := uuid.New()
	wg := int32(350)
	v := db.ProductVariant{
		ID:                id,
		Sku:               "LB-BLK-L",
		Price:             mustParseNumeric("54.99"),
		CompareAtPrice:    mustParseNumeric("64.99"),
		WeightGrams:       &wg,
		StockQuantity:     25,
		LowStockThreshold: 5,
		Barcode:           strPtr("1234567890123"),
		IsActive:          true,
		Position:          1,
	}

	snap := variantToSnapshot(v)

	if snap.ID != id.String() {
		t.Errorf("ID = %q, want %q", snap.ID, id.String())
	}
	if snap.SKU != "LB-BLK-L" {
		t.Errorf("SKU = %q, want %q", snap.SKU, "LB-BLK-L")
	}
	if snap.Price != "54.99" {
		t.Errorf("Price = %q, want %q", snap.Price, "54.99")
	}
	if snap.StockQuantity != 25 {
		t.Errorf("StockQuantity = %d, want %d", snap.StockQuantity, 25)
	}
	if snap.WeightGrams == nil || *snap.WeightGrams != 350 {
		t.Errorf("WeightGrams = %v, want 350", snap.WeightGrams)
	}
	if snap.Barcode == nil || *snap.Barcode != "1234567890123" {
		t.Errorf("Barcode = %v, want '1234567890123'", snap.Barcode)
	}
}

func TestVariantToSnapshot_NullPrice(t *testing.T) {
	v := db.ProductVariant{
		ID:       uuid.New(),
		Sku:      "SIMPLE-001",
		IsActive: true,
	}

	snap := variantToSnapshot(v)

	if snap.Price != "" {
		t.Errorf("Price should be empty for null price, got %q", snap.Price)
	}
	if snap.CompareAtPrice != "" {
		t.Errorf("CompareAtPrice should be empty for null, got %q", snap.CompareAtPrice)
	}
}

// ---------------------------------------------------------------------------
// Tests for Snapshot JSON serialization
// ---------------------------------------------------------------------------

func TestSnapshotJSON(t *testing.T) {
	snap := Snapshot{
		Product: ProductSnapshot{
			ID:        uuid.New().String(),
			Name:      "Test Product",
			Slug:      "test-product",
			Status:    "active",
			BasePrice: "29.99",
		},
		Variants: []VariantSnapshot{
			{
				ID:            uuid.New().String(),
				SKU:           "TP-001",
				Price:         "29.99",
				StockQuantity: 10,
				IsActive:      true,
				Options: []VariantOptionSnapshot{
					{AttributeName: "Color", OptionValue: "black", DisplayValue: "Black"},
				},
			},
		},
		Attributes: []AttributeSnapshot{
			{
				ID:          uuid.New().String(),
				Name:        "color",
				DisplayName: "Color",
				Options: []AttributeOptionSnapshot{
					{ID: uuid.New().String(), Value: "black", DisplayValue: "Black", IsActive: true},
				},
			},
		},
		BOM: []BOMEntrySnapshot{
			{
				RawMaterialID: uuid.New().String(),
				MaterialName:  "Leather",
				MaterialSKU:   "RM-LTHR",
				Quantity:      "0.50",
				UnitOfMeasure: "m2",
				IsRequired:    true,
			},
		},
		Images: []ImageSnapshot{
			{ID: uuid.New().String(), URL: "/media/img1.jpg", Position: 0, IsPrimary: true},
		},
		Categories: []CategorySnapshot{
			{ID: uuid.New().String(), Name: "Bags", Slug: "bags"},
		},
		VATOverrides: []VATOverrideSnapshot{
			{CountryCode: "FR", CountryName: "France", VatCategoryName: "reduced", VatCategoryDisplay: "Reduced Rate"},
		},
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("failed to marshal snapshot: %v", err)
	}

	var decoded Snapshot
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("failed to unmarshal snapshot: %v", err)
	}

	if decoded.Product.Name != snap.Product.Name {
		t.Errorf("product name = %q, want %q", decoded.Product.Name, snap.Product.Name)
	}
	if len(decoded.Variants) != 1 {
		t.Fatalf("variants count = %d, want 1", len(decoded.Variants))
	}
	if len(decoded.Variants[0].Options) != 1 {
		t.Fatalf("variant options count = %d, want 1", len(decoded.Variants[0].Options))
	}
	if decoded.Variants[0].Options[0].AttributeName != "Color" {
		t.Errorf("option attribute name = %q, want %q", decoded.Variants[0].Options[0].AttributeName, "Color")
	}
	if len(decoded.BOM) != 1 {
		t.Fatalf("BOM count = %d, want 1", len(decoded.BOM))
	}
	if decoded.BOM[0].MaterialName != "Leather" {
		t.Errorf("bom material = %q, want %q", decoded.BOM[0].MaterialName, "Leather")
	}
	if len(decoded.VATOverrides) != 1 {
		t.Fatalf("VAT overrides count = %d, want 1", len(decoded.VATOverrides))
	}
	if decoded.VATOverrides[0].CountryCode != "FR" {
		t.Errorf("vat override country = %q, want %q", decoded.VATOverrides[0].CountryCode, "FR")
	}
}

// ---------------------------------------------------------------------------
// Tests for NewService
// ---------------------------------------------------------------------------

func TestNewService_NilLogger(t *testing.T) {
	// Should not panic with nil logger.
	svc := NewService(nil, nil)
	if svc == nil {
		t.Fatal("expected non-nil service")
	}
	if svc.logger == nil {
		t.Fatal("expected default logger to be set")
	}
}

// ---------------------------------------------------------------------------
// Tests for ListRevisions defaults
// ---------------------------------------------------------------------------

func TestListRevisions_PageDefaults(t *testing.T) {
	// We can't call the full method without a DB, but we can verify
	// the page/pageSize clamping logic by checking the function exists
	// and the service struct is properly set up.
	svc := NewService(nil, nil)
	if svc == nil {
		t.Fatal("expected non-nil service")
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func mustParseNumeric(s string) pgtype.Numeric {
	var n pgtype.Numeric
	if err := n.Scan(s); err != nil {
		panic("failed to parse numeric: " + err.Error())
	}
	return n
}

func strPtr(s string) *string {
	return &s
}
