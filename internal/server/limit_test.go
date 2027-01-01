package server

import (
	"testing"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/grpc/health/grpc_health_v1"
)

func TestOnlyPublicReadsAreLimited(t *testing.T) {
	limited := publicReads()
	for method, want := range map[string]bool{
		pb.CatalogService_Search_FullMethodName: true, pb.CatalogService_ListReleases_FullMethodName: true, pb.LibraryService_ListReleaseReviews_FullMethodName: true,
		pb.SocialService_GetUserStatistics_FullMethodName: true,
		pb.AccountService_Login_FullMethodName:            false, pb.AccountService_RefreshToken_FullMethodName: false, pb.AccountService_Logout_FullMethodName: false,
		pb.AccountService_GetMe_FullMethodName: false, pb.AdminService_ListUsers_FullMethodName: false, grpc_health_v1.Health_Check_FullMethodName: false,
	} {
		if limited[method] != want {
			t.Errorf("%s limited = %v", method, limited[method])
		}
	}
}
