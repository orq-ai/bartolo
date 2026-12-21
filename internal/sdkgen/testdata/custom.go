package demo

import "context"

// FirstID is a hand-written helper next to the generated List method.
func (w *WidgetsService) FirstID(ctx context.Context) (string, error) {
	page, err := w.List(ctx, WidgetsListParams{Limit: Ptr(int32(1))})
	if err != nil || len(page.Data) == 0 {
		return "", err
	}
	return page.Data[0].ID, nil
}
