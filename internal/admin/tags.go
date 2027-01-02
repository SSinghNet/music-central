package admin

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

const longestTag = 100

func (s *Service) AddReleaseTag(ctx context.Context, req *pb.AddReleaseTagRequest) (*pb.AddReleaseTagResponse, error) {
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	name, err := api.Text("name", req.GetName(), 1, longestTag)
	if err != nil {
		return nil, err
	}
	var tag *pb.Tag
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockReleaseForTag(ctx, releaseID); err != nil {
			return api.OrNotFound(err, "release")
		}
		tagID, err := store.TagByHand(ctx, q, name)
		if err != nil {
			return err
		}
		if err := q.PutManualReleaseTag(ctx, db.PutManualReleaseTagParams{ReleaseID: releaseID, TagID: tagID}); err != nil {
			return err
		}
		tag, err = tagMessage(ctx, q, tagID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.AddReleaseTagResponse{Tag: &pb.ReleaseTag{Id: tag.GetId(), Name: tag.GetName(), Source: pb.TagSource_TAG_SOURCE_MANUAL}}, nil
}

func (s *Service) RemoveReleaseTag(ctx context.Context, req *pb.RemoveReleaseTagRequest) (*pb.RemoveReleaseTagResponse, error) {
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	tagID, err := api.ParseID("tag_id", req.GetTagId())
	if err != nil {
		return nil, err
	}
	deleted, err := s.queries.DeleteReleaseTag(ctx, db.DeleteReleaseTagParams{ReleaseID: releaseID, TagID: tagID})
	if err := api.MustExist(deleted > 0, err, "release tag"); err != nil {
		return nil, err
	}
	return &pb.RemoveReleaseTagResponse{}, nil
}

func (s *Service) UpdateTag(ctx context.Context, req *pb.UpdateTagRequest) (*pb.UpdateTagResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	if req.Name != nil {
		name, err := api.Text("name", req.GetName(), 1, longestTag)
		if err != nil {
			return nil, err
		}
		err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
			if err := q.LockOldTagNames(ctx); err != nil {
				return err
			}
			if err := q.PutOldTagName(ctx, db.PutOldTagNameParams{ID: id, LeadsTo: &id}); err != nil {
				return err
			}
			renamed, err := q.RenameTag(ctx, db.RenameTagParams{ID: id, Name: name})
			if err := api.MustExist(renamed > 0, err, "tag"); err != nil {
				return err
			}
			return q.DeleteOldTagName(ctx, name)
		})
		if api.IsUniqueViolation(err) {
			return nil, status.Error(codes.AlreadyExists, "a tag with this name already exists, merge them instead")
		}
		if err != nil {
			return nil, err
		}
	}
	tag, err := tagMessage(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateTagResponse{Tag: tag}, nil
}

func (s *Service) DeleteTag(ctx context.Context, req *pb.DeleteTagRequest) (*pb.DeleteTagResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if err := q.LockOldTagNames(ctx); err != nil {
			return err
		}
		if err := q.PutOldTagName(ctx, db.PutOldTagNameParams{ID: id}); err != nil {
			return err
		}
		deleted, err := q.DeleteTag(ctx, id)
		return api.MustExist(deleted > 0, err, "tag")
	})
	if err != nil {
		return nil, err
	}
	return &pb.DeleteTagResponse{}, nil
}

func (s *Service) MergeTag(ctx context.Context, req *pb.MergeTagRequest) (*pb.MergeTagResponse, error) {
	from, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	to, err := api.ParseID("into_tag_id", req.GetIntoTagId())
	if err != nil {
		return nil, err
	}
	if from == to {
		return nil, api.Invalid("into_tag_id", "must be a different tag")
	}
	var tag *pb.Tag
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if err := q.LockOldTagNames(ctx); err != nil {
			return err
		}
		locked, err := q.LockTags(ctx, []uuid.UUID{from, to})
		if err := api.MustExist(len(locked) == 2, err, "tag"); err != nil {
			return err
		}
		if err := q.CopyTagReleases(ctx, db.CopyTagReleasesParams{FromTagID: from, ToTagID: to}); err != nil {
			return err
		}
		if err := q.MoveOldTagNames(ctx, db.MoveOldTagNamesParams{FromTagID: from, ToTagID: to}); err != nil {
			return err
		}
		if err := q.PutOldTagName(ctx, db.PutOldTagNameParams{ID: from, LeadsTo: &to}); err != nil {
			return err
		}
		if _, err := q.DeleteTag(ctx, from); err != nil {
			return err
		}
		tag, err = tagMessage(ctx, q, to)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.MergeTagResponse{Tag: tag}, nil
}

func tagMessage(ctx context.Context, q *db.Queries, id uuid.UUID) (*pb.Tag, error) {
	tags, err := store.Tags(ctx, q, []uuid.UUID{id})
	if err := api.MustExist(len(tags) == 1, err, "tag"); err != nil {
		return nil, err
	}
	return tags[0], nil
}
