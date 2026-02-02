package segmentation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/domain/vos"
)

// mockRepository implements GetUserSegmentationsRelationalRepository for testing.
type mockRepository struct {
	data []entities.Segmentation
	err  error

	// Captured call arguments for verification
	calledWithUserID int32
	calledWithPage   vos.Page
}

func (m *mockRepository) GetUserSegmentationsPaginated(ctx context.Context, userID int32, page vos.Page) ([]entities.Segmentation, error) {
	m.calledWithUserID = userID
	m.calledWithPage = page

	if m.err != nil {
		return nil, m.err
	}
	return m.data, nil
}

func TestGetUserSegmentations_EmptyCursor(t *testing.T) {
	t.Parallel()

	testID := uuid.New()
	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: testID.String(), Type: entities.SegTypeSpecialty, Name: "Cardiology", Data: json.RawMessage(`{}`)},
		},
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, err := vos.NewPage("", 10)
	if err != nil {
		t.Fatalf("failed to create page: %v", err)
	}

	input := GetUserSegmentationsInput{
		UserID: 123,
		Page:   page,
	}

	output, err := uc.GetUserSegmentations(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify repository was called with nil UUID for empty cursor
	if repo.calledWithPage.Cursor != uuid.Nil {
		t.Errorf("expected nil UUID cursor, got %v", repo.calledWithPage.Cursor)
	}
	if repo.calledWithUserID != 123 {
		t.Errorf("expected userID 123, got %d", repo.calledWithUserID)
	}
	if repo.calledWithPage.Limit != 10 {
		t.Errorf("expected limit 10, got %d", repo.calledWithPage.Limit)
	}

	if len(output.Specialties) != 1 {
		t.Errorf("expected 1 specialty, got %d", len(output.Specialties))
	}
}

func TestGetUserSegmentations_ValidCursor(t *testing.T) {
	t.Parallel()

	cursorUUID := uuid.New()
	testID := uuid.New()
	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: testID.String(), Type: entities.SegTypeDrug, Name: "Aspirin", Data: json.RawMessage(`{"dosage":"100mg"}`)},
		},
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, err := vos.NewPage(cursorUUID.String(), 20)
	if err != nil {
		t.Fatalf("failed to create page: %v", err)
	}

	input := GetUserSegmentationsInput{
		UserID: 456,
		Page:   page,
	}

	output, err := uc.GetUserSegmentations(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify cursor was correctly parsed and passed to repository
	if repo.calledWithPage.Cursor != cursorUUID {
		t.Errorf("expected cursor %v, got %v", cursorUUID, repo.calledWithPage.Cursor)
	}

	if len(output.Drugs) != 1 {
		t.Errorf("expected 1 drug, got %d", len(output.Drugs))
	}
	if output.Drugs[0].Name != "Aspirin" {
		t.Errorf("expected drug name 'Aspirin', got %q", output.Drugs[0].Name)
	}
}

func TestGetUserSegmentations_GroupingByType(t *testing.T) {
	t.Parallel()

	specialtyID1, specialtyID2 := uuid.New(), uuid.New()
	drugID1, drugID2, drugID3 := uuid.New(), uuid.New(), uuid.New()
	patientID := uuid.New()

	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: specialtyID1.String(), Type: entities.SegTypeSpecialty, Name: "Cardiology", Data: json.RawMessage(`{"code":"C01"}`)},
			{ID: drugID1.String(), Type: entities.SegTypeDrug, Name: "Aspirin", Data: json.RawMessage(`{"ndc":"12345"}`)},
			{ID: specialtyID2.String(), Type: entities.SegTypeSpecialty, Name: "Neurology", Data: json.RawMessage(`{"code":"N01"}`)},
			{ID: drugID2.String(), Type: entities.SegTypeDrug, Name: "Ibuprofen", Data: json.RawMessage(`{"ndc":"67890"}`)},
			{ID: patientID.String(), Type: entities.SegTypePatient, Name: "Diabetes", Data: json.RawMessage(`{"icd":"E11"}`)},
			{ID: drugID3.String(), Type: entities.SegTypeDrug, Name: "Paracetamol", Data: json.RawMessage(`{}`)},
		},
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, _ := vos.NewPage("", 100)
	input := GetUserSegmentationsInput{
		UserID: 1,
		Page:   page,
	}

	output, err := uc.GetUserSegmentations(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify grouping counts
	if len(output.Specialties) != 2 {
		t.Errorf("expected 2 specialties, got %d", len(output.Specialties))
	}
	if len(output.Drugs) != 3 {
		t.Errorf("expected 3 drugs, got %d", len(output.Drugs))
	}
	if len(output.Patients) != 1 {
		t.Errorf("expected 1 patient, got %d", len(output.Patients))
	}

	// Verify specialty names preserved in order
	expectedSpecialties := []string{"Cardiology", "Neurology"}
	for i, s := range output.Specialties {
		if s.Name != expectedSpecialties[i] {
			t.Errorf("specialty[%d]: expected %q, got %q", i, expectedSpecialties[i], s.Name)
		}
	}

	// Verify drug names preserved in order
	expectedDrugs := []string{"Aspirin", "Ibuprofen", "Paracetamol"}
	for i, d := range output.Drugs {
		if d.Name != expectedDrugs[i] {
			t.Errorf("drug[%d]: expected %q, got %q", i, expectedDrugs[i], d.Name)
		}
	}

	// Verify patient
	if output.Patients[0].Name != "Diabetes" {
		t.Errorf("expected patient name 'Diabetes', got %q", output.Patients[0].Name)
	}

	// Verify IDs are correctly converted to strings
	if output.Specialties[0].ID != specialtyID1.String() {
		t.Errorf("expected specialty ID %s, got %s", specialtyID1.String(), output.Specialties[0].ID)
	}

	// Verify Data is preserved
	if string(output.Patients[0].Data) != `{"icd":"E11"}` {
		t.Errorf("expected patient data %q, got %q", `{"icd":"E11"}`, string(output.Patients[0].Data))
	}
}

func TestGetUserSegmentations_NextCursorOnFullPage(t *testing.T) {
	t.Parallel()

	id1, id2, id3 := uuid.New(), uuid.New(), uuid.New()
	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: id1.String(), Type: entities.SegTypeSpecialty, Name: "A", Data: json.RawMessage(`{}`)},
			{ID: id2.String(), Type: entities.SegTypeDrug, Name: "B", Data: json.RawMessage(`{}`)},
			{ID: id3.String(), Type: entities.SegTypePatient, Name: "C", Data: json.RawMessage(`{}`)},
		},
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, _ := vos.NewPage("", 3) // Exactly matches number of rows returned
	input := GetUserSegmentationsInput{
		UserID: 1,
		Page:   page,
	}

	output, err := uc.GetUserSegmentations(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// NextCursor should be set to last ID when page is full
	if output.NextCursor != id3.String() {
		t.Errorf("expected NextCursor %s, got %q", id3.String(), output.NextCursor)
	}
}

func TestGetUserSegmentations_NextCursorEmptyOnPartialPage(t *testing.T) {
	t.Parallel()

	id1, id2 := uuid.New(), uuid.New()
	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: id1.String(), Type: entities.SegTypeSpecialty, Name: "A", Data: json.RawMessage(`{}`)},
			{ID: id2.String(), Type: entities.SegTypeDrug, Name: "B", Data: json.RawMessage(`{}`)},
		},
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, _ := vos.NewPage("", 10) // Larger than rows returned
	input := GetUserSegmentationsInput{
		UserID: 1,
		Page:   page,
	}

	output, err := uc.GetUserSegmentations(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// NextCursor should be empty when page is partial (no more data)
	if output.NextCursor != "" {
		t.Errorf("expected empty NextCursor, got %q", output.NextCursor)
	}
}

func TestGetUserSegmentations_EmptyResults(t *testing.T) {
	t.Parallel()

	repo := &mockRepository{
		data: []entities.Segmentation{}, // Empty results
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, _ := vos.NewPage("", 100)
	input := GetUserSegmentationsInput{
		UserID: 999,
		Page:   page,
	}

	output, err := uc.GetUserSegmentations(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// All slices should be empty but not nil
	if output.Specialties == nil {
		t.Error("expected non-nil Specialties slice")
	}
	if len(output.Specialties) != 0 {
		t.Errorf("expected 0 specialties, got %d", len(output.Specialties))
	}
	if output.Drugs == nil {
		t.Error("expected non-nil Drugs slice")
	}
	if len(output.Drugs) != 0 {
		t.Errorf("expected 0 drugs, got %d", len(output.Drugs))
	}
	if output.Patients == nil {
		t.Error("expected non-nil Patients slice")
	}
	if len(output.Patients) != 0 {
		t.Errorf("expected 0 patients, got %d", len(output.Patients))
	}
	if output.NextCursor != "" {
		t.Errorf("expected empty NextCursor, got %q", output.NextCursor)
	}
}

func TestGetUserSegmentations_RepositoryError(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("database connection failed") //nolint:err113 // Test error
	repo := &mockRepository{
		err: expectedErr,
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, _ := vos.NewPage("", 10)
	input := GetUserSegmentationsInput{
		UserID: 1,
		Page:   page,
	}

	_, err := uc.GetUserSegmentations(context.Background(), input)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, expectedErr) {
		t.Errorf("expected error %v, got %v", expectedErr, err)
	}
}

func TestGetUserSegmentations_UnknownSegmentationType(t *testing.T) {
	t.Parallel()

	knownID := uuid.New()
	unknownID := uuid.New()
	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: knownID.String(), Type: entities.SegTypeSpecialty, Name: "Known", Data: json.RawMessage(`{}`)},
			{ID: unknownID.String(), Type: "unknown_type", Name: "Unknown", Data: json.RawMessage(`{}`)},
		},
	}
	uc := NewGetUserSegmentationsUsecase(repo)

	page, _ := vos.NewPage("", 10)
	input := GetUserSegmentationsInput{
		UserID: 1,
		Page:   page,
	}

	_, err := uc.GetUserSegmentations(context.Background(), input)

	// Unknown types should now fail fast (data integrity issue)
	if err == nil {
		t.Fatal("expected error for unknown segmentation type, got nil")
	}

	if !errors.Is(err, entities.ErrUnknownSegmentationType) {
		t.Errorf("expected ErrUnknownSegmentationType, got: %v", err)
	}
}

func TestNew(t *testing.T) {
	t.Parallel()

	repo := &mockRepository{}
	uc := NewGetUserSegmentationsUsecase(repo)

	if uc == nil {
		t.Fatal("expected non-nil GetUserSegmentationsUsecase")
	}
	if uc.repo != repo {
		t.Error("expected repo to be set on GetUserSegmentationsUsecase")
	}
}
