package medicine

import (
	"bytes"
	"context"
	"encoding/json"
)

// The medicine box's requests, shared by the host WebChat's HTTP handlers
// and the link's medicine domain methods. Each returns the package's typed
// errors; entries map them onto their protocol.

// SyncRequest asks for one page of the box from a cursor; both fields are
// required.
type SyncRequest struct {
	Cursor *string `json:"cursor"`
	Limit  *int    `json:"limit"`
}

// SyncRequested answers a SyncRequest.
func (s *Service) SyncRequested(ctx context.Context, owner string, req SyncRequest) (SyncPage, error) {
	if req.Cursor == nil || req.Limit == nil {
		return SyncPage{}, ErrInvalid
	}
	return s.Sync(ctx, owner, *req.Cursor, *req.Limit)
}

// OperationReceipt is the receipt of one operation, or ErrNotFound.
func (s *Service) OperationReceipt(ctx context.Context, owner, operationID string) (OperationResult, error) {
	out, ok, err := s.Operation(ctx, owner, operationID)
	if err == nil && !ok {
		err = ErrNotFound
	}
	return out, err
}

// ItemRequest creates, updates or deletes one item.
type ItemRequest struct {
	OperationID string          `json:"operation_id"`
	BaseVersion *int64          `json:"base_version,omitempty"`
	Item        json.RawMessage `json:"item,omitempty"`
	// ItemID comes from the route (HTTP) or the method arguments (link).
	ItemID string `json:"-"`
}

// ItemResult is the item after a create or update, or Deleted.
type ItemResult struct {
	Item    *Item
	Deleted bool
}

// MarshalJSON is the answer the box reads: the item, or {"deleted":true}.
func (r ItemResult) MarshalJSON() ([]byte, error) {
	if r.Deleted {
		return json.Marshal(map[string]any{"deleted": true})
	}
	return json.Marshal(r.Item)
}

// WriteItem applies one item request as a batch of one.
func (s *Service) WriteItem(ctx context.Context, owner, operation string, req ItemRequest) (ItemResult, error) {
	entry := Entry{EntryID: "item", ID: req.ItemID}
	if operation == OperationCreate {
		if req.BaseVersion != nil || entry.ID != "" {
			return ItemResult{}, ErrInvalid
		}
	} else {
		if req.BaseVersion == nil || entry.ID == "" {
			return ItemResult{}, ErrInvalid
		}
		entry.BaseVersion = *req.BaseVersion
	}
	if operation == OperationDelete {
		if len(req.Item) > 0 {
			return ItemResult{}, ErrInvalid
		}
	} else {
		var err error
		if entry.Fields, err = decodeFields(req.Item); err != nil {
			return ItemResult{}, err
		}
	}
	receipt, err := s.Apply(ctx, owner, Batch{OperationID: req.OperationID, Operation: operation, Items: []Entry{entry}})
	if err != nil {
		return ItemResult{}, err
	}
	if operation == OperationDelete {
		return ItemResult{Deleted: true}, nil
	}
	return ItemResult{Item: receipt.Items[0].After}, nil
}

// BatchRequest creates or updates up to MaxBatch items at once.
type BatchRequest struct {
	OperationID string `json:"operation_id"`
	Operation   string `json:"operation"`
	Items       []struct {
		EntryID     string          `json:"entry_id"`
		ID          string          `json:"id,omitempty"`
		BaseVersion int64           `json:"base_version,omitempty"`
		Fields      json.RawMessage `json:"fields"`
	} `json:"items"`
}

// ApplyBatch applies a batch request.
func (s *Service) ApplyBatch(ctx context.Context, owner string, req BatchRequest) (Receipt, error) {
	if len(req.Items) > MaxBatch || req.Operation != OperationCreate && req.Operation != OperationUpdate {
		return Receipt{}, ErrInvalid
	}
	batch := Batch{OperationID: req.OperationID, Operation: req.Operation}
	for _, entry := range req.Items {
		fields, err := decodeFields(entry.Fields)
		if err != nil {
			return Receipt{}, err
		}
		batch.Items = append(batch.Items, Entry{EntryID: entry.EntryID, ID: entry.ID, BaseVersion: entry.BaseVersion, Fields: fields})
	}
	return s.Apply(ctx, owner, batch)
}

// ImportItemsRequest imports up to MaxImport items kept on a device.
type ImportItemsRequest struct {
	OperationID    string            `json:"operation_id"`
	InstallationID string            `json:"installation_id"`
	Items          []json.RawMessage `json:"items"`
}

// ImportItems imports the items of an import request.
func (s *Service) ImportItems(ctx context.Context, owner string, req ImportItemsRequest) (ImportResult, error) {
	if len(req.Items) > MaxImport {
		return ImportResult{}, ErrInvalid
	}
	request := ImportRequest{OperationID: req.OperationID, InstallationID: req.InstallationID}
	for _, raw := range req.Items {
		var item Item
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&item) != nil {
			return ImportResult{}, ErrInvalid
		}
		var keys map[string]json.RawMessage
		if json.Unmarshal(raw, &keys) != nil {
			return ImportResult{}, ErrInvalid
		}
		for _, name := range []string{"name", "category", "quantity", "unit", "expires_on", "no_expiry"} {
			if value, ok := keys[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return ImportResult{}, ErrInvalid
			}
		}
		request.Items = append(request.Items, item)
	}
	return s.Import(ctx, owner, request)
}

// decodeFields reads an item's fields; every required field must be
// present and not null.
func decodeFields(raw json.RawMessage) (Fields, error) {
	var fields Fields
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&fields) != nil {
		return fields, ErrInvalid
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil {
		return fields, ErrInvalid
	}
	for _, name := range []string{"name", "category", "quantity", "unit", "expires_on", "no_expiry"} {
		value, ok := keys[name]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fields, ErrInvalid
		}
	}
	return fields, nil
}
