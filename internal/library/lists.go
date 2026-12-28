package library

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	longestListName        = 200
	longestListDescription = 5000
)

func (s *Service) ListUserLists(ctx context.Context, req *pb.ListUserListsRequest) (*pb.ListUserListsResponse, error) {
	id, page, err := s.userPage(ctx, req.GetUserId(), req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	found, err := api.ListIDs(page, func(limit, offset int32) ([]db.ListUserListIDsRow, error) {
		return s.queries.ListUserListIDs(ctx, db.ListUserListIDsParams{UserID: id, RowLimit: limit, RowOffset: offset})
	})
	if err != nil {
		return nil, err
	}
	lists, err := s.view.Lists(ctx, s.queries, found.Rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListUserListsResponse{Lists: lists, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) ListMyLists(ctx context.Context, req *pb.ListMyListsRequest) (*pb.ListMyListsResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	var releaseID uuid.UUID
	if req.GetReleaseId() != "" {
		if releaseID, err = api.ParseID("release_id", req.GetReleaseId()); err != nil {
			return nil, err
		}
		exists, err := s.queries.ReleaseExists(ctx, releaseID)
		if err := api.MustExist(exists, err, "release"); err != nil {
			return nil, err
		}
	}
	found, err := api.ListIDs(page, func(limit, offset int32) ([]db.ListUserListIDsRow, error) {
		return s.queries.ListUserListIDs(ctx, db.ListUserListIDsParams{UserID: user.ID, RowLimit: limit, RowOffset: offset})
	})
	if err != nil {
		return nil, err
	}
	lists, err := s.view.Lists(ctx, s.queries, found.Rows)
	if err != nil {
		return nil, err
	}
	itemIDs := map[string]string{}
	if req.GetReleaseId() != "" {
		items, err := s.queries.ReleaseListItems(ctx, db.ReleaseListItemsParams{ReleaseID: releaseID, ListIds: found.Rows})
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			itemIDs[item.ListID.String()] = item.ID.String()
		}
	}
	resp := &pb.ListMyListsResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, list := range lists {
		resp.Lists = append(resp.Lists, &pb.MyList{List: list, ItemId: itemIDs[list.GetId()]})
	}
	return resp, nil
}

func (s *Service) CreateList(ctx context.Context, req *pb.CreateListRequest) (*pb.CreateListResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	name, err := api.Text("name", req.GetName(), 1, longestListName)
	if err != nil {
		return nil, err
	}
	description, err := api.Text("description", req.GetDescription(), 0, longestListDescription)
	if err != nil {
		return nil, err
	}
	id := uuid.Must(uuid.NewV7())
	if err := s.queries.InsertList(ctx, db.InsertListParams{ID: id, UserID: user.ID, Name: name, Description: description}); err != nil {
		return nil, err
	}
	list, err := s.list(ctx, id)
	if err != nil {
		return nil, err
	}
	return &pb.CreateListResponse{List: list}, nil
}

func (s *Service) GetList(ctx context.Context, req *pb.GetListRequest) (*pb.GetListResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	list, err := s.list(ctx, id)
	if err != nil {
		return nil, err
	}
	return &pb.GetListResponse{List: list}, nil
}

func (s *Service) UpdateList(ctx context.Context, req *pb.UpdateListRequest) (*pb.UpdateListResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	if req.Name != nil {
		if *req.Name, err = api.Text("name", *req.Name, 1, longestListName); err != nil {
			return nil, err
		}
	}
	if req.Description != nil {
		if *req.Description, err = api.Text("description", *req.Description, 0, longestListDescription); err != nil {
			return nil, err
		}
	}
	if err := s.changeList(ctx, id, func(q *db.Queries) error {
		return q.UpdateList(ctx, db.UpdateListParams{ID: id, Name: req.Name, Description: req.Description})
	}); err != nil {
		return nil, err
	}
	list, err := s.list(ctx, id)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateListResponse{List: list}, nil
}

func (s *Service) DeleteList(ctx context.Context, req *pb.DeleteListRequest) (*pb.DeleteListResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.changeList(ctx, id, func(q *db.Queries) error {
		return q.DeleteList(ctx, id)
	}); err != nil {
		return nil, err
	}
	return &pb.DeleteListResponse{}, nil
}

func (s *Service) ListListItems(ctx context.Context, req *pb.ListListItemsRequest) (*pb.ListListItemsResponse, error) {
	id, err := api.ParseID("list_id", req.GetListId())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.ListExists(ctx, id)
	if err := api.MustExist(exists, err, "list"); err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListItemsRow, error) {
		return s.queries.ListItems(ctx, db.ListItemsParams{ListID: id, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListItemsRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var rows []db.GetListItemRow
	for _, row := range found.Rows {
		rows = append(rows, db.GetListItemRow{ID: row.ID, ReleaseID: row.ReleaseID, Position: row.Position})
	}
	items, err := s.items(ctx, rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListListItemsResponse{Items: items, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) AddListItem(ctx context.Context, req *pb.AddListItemRequest) (*pb.AddListItemResponse, error) {
	listID, err := api.ParseID("list_id", req.GetListId())
	if err != nil {
		return nil, err
	}
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	id := uuid.Must(uuid.NewV7())
	err = s.changeList(ctx, listID, func(q *db.Queries) error {
		count, err := q.CountListItems(ctx, listID)
		if err != nil {
			return err
		}
		position := count + 1
		if req.Position != nil {
			position = *req.Position
		}
		if position < 1 || position > count+1 {
			return api.Invalid("position", "must be from 1 to %d", count+1)
		}
		if err := q.ShiftListItems(ctx, db.ShiftListItemsParams{ListID: listID, FirstPosition: position, LastPosition: count, ShiftBy: 1}); err != nil {
			return err
		}
		return q.InsertListItem(ctx, db.InsertListItemParams{ID: id, ListID: listID, ReleaseID: releaseID, Position: position})
	})
	switch {
	case api.IsForeignKeyViolation(err):
		return nil, api.NotFound("release")
	case api.IsUniqueViolation(err):
		return nil, status.Error(codes.AlreadyExists, "release is already in the list")
	case err != nil:
		return nil, err
	}
	item, err := s.item(ctx, listID, id)
	if err != nil {
		return nil, err
	}
	return &pb.AddListItemResponse{Item: item}, nil
}

func (s *Service) MoveListItem(ctx context.Context, req *pb.MoveListItemRequest) (*pb.MoveListItemResponse, error) {
	listID, itemID, err := itemIDs(req.GetListId(), req.GetItemId())
	if err != nil {
		return nil, err
	}
	if err := s.changeList(ctx, listID, func(q *db.Queries) error {
		item, err := q.GetListItem(ctx, db.GetListItemParams{ID: itemID, ListID: listID})
		if err != nil {
			return api.OrNotFound(err, "list item")
		}
		count, err := q.CountListItems(ctx, listID)
		if err != nil {
			return err
		}
		to := req.GetPosition()
		if to < 1 || to > count {
			return api.Invalid("position", "must be from 1 to %d", count)
		}
		if err := q.DeferConstraints(ctx); err != nil {
			return err
		}
		if to > item.Position {
			err = q.ShiftListItems(ctx, db.ShiftListItemsParams{ListID: listID, FirstPosition: item.Position + 1, LastPosition: to, ShiftBy: -1})
		} else {
			err = q.ShiftListItems(ctx, db.ShiftListItemsParams{ListID: listID, FirstPosition: to, LastPosition: item.Position - 1, ShiftBy: 1})
		}
		if err != nil {
			return err
		}
		return q.SetListItemPosition(ctx, db.SetListItemPositionParams{ID: itemID, Position: to})
	}); err != nil {
		return nil, err
	}
	item, err := s.item(ctx, listID, itemID)
	if err != nil {
		return nil, err
	}
	return &pb.MoveListItemResponse{Item: item}, nil
}

func (s *Service) RemoveListItem(ctx context.Context, req *pb.RemoveListItemRequest) (*pb.RemoveListItemResponse, error) {
	listID, itemID, err := itemIDs(req.GetListId(), req.GetItemId())
	if err != nil {
		return nil, err
	}
	if err := s.changeList(ctx, listID, func(q *db.Queries) error {
		item, err := q.GetListItem(ctx, db.GetListItemParams{ID: itemID, ListID: listID})
		if err != nil {
			return api.OrNotFound(err, "list item")
		}
		count, err := q.CountListItems(ctx, listID)
		if err != nil {
			return err
		}
		if err := q.DeleteListItem(ctx, itemID); err != nil {
			return err
		}
		return q.ShiftListItems(ctx, db.ShiftListItemsParams{ListID: listID, FirstPosition: item.Position + 1, LastPosition: count, ShiftBy: -1})
	}); err != nil {
		return nil, err
	}
	return &pb.RemoveListItemResponse{}, nil
}

func (s *Service) changeList(ctx context.Context, id uuid.UUID, change func(*db.Queries) error) error {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return err
	}
	return database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		owner, err := q.LockListOwner(ctx, id)
		if err != nil {
			return api.OrNotFound(err, "list")
		}
		if owner != user.ID {
			return status.Error(codes.PermissionDenied, "only the owner can change a list")
		}
		if err := change(q); err != nil {
			return err
		}
		return q.TouchList(ctx, id)
	})
}

func (s *Service) list(ctx context.Context, id uuid.UUID) (*pb.List, error) {
	lists, err := s.view.Lists(ctx, s.queries, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	if len(lists) == 0 {
		return nil, api.NotFound("list")
	}
	return lists[0], nil
}

func (s *Service) item(ctx context.Context, listID, id uuid.UUID) (*pb.ListItem, error) {
	row, err := s.queries.GetListItem(ctx, db.GetListItemParams{ID: id, ListID: listID})
	if err != nil {
		return nil, api.OrNotFound(err, "list item")
	}
	items, err := s.items(ctx, []db.GetListItemRow{row})
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

func (s *Service) items(ctx context.Context, rows []db.GetListItemRow) ([]*pb.ListItem, error) {
	var releaseIDs []uuid.UUID
	for _, row := range rows {
		releaseIDs = append(releaseIDs, row.ReleaseID)
	}
	releases, err := s.view.SummariesByID(ctx, s.queries, releaseIDs)
	if err != nil {
		return nil, err
	}
	var items []*pb.ListItem
	for _, row := range rows {
		items = append(items, &pb.ListItem{Id: row.ID.String(), Position: row.Position, Release: releases[row.ReleaseID]})
	}
	return items, nil
}

func itemIDs(rawListID, rawItemID string) (listID, itemID uuid.UUID, err error) {
	if listID, err = api.ParseID("list_id", rawListID); err != nil {
		return
	}
	itemID, err = api.ParseID("item_id", rawItemID)
	return
}
