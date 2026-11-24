package work_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

type ticketIssuer struct {
	ticket     work.DownloadTicket
	err        error
	objectKeys []string
}

func (i *ticketIssuer) IssueDownload(_ context.Context, objectKey string) (work.DownloadTicket, error) {
	i.objectKeys = append(i.objectKeys, objectKey)
	return i.ticket, i.err
}

func downloadCore(t *testing.T, artifacts []work.ArtifactRef, support work.Support, issuer *ticketIssuer) (work.Work, *memRepo, *fakeClock) {
	t.Helper()
	repo := newMemRepo()
	clk := newFakeClock()
	record := work.WorkRecord{WorkID: "work-a", Title: "A", Support: support, Artifacts: artifacts}
	if err := repo.Create(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	core := work.NewWorkCore(repo, nil, clk, &seqIDGen{}, acceptingInspector{}, work.WithArtifactTicketIssuer(issuer))
	return core, repo, clk
}

func TestArtifactDownloadSelectsOnlyRegisteredProjectAndThumbnail(t *testing.T) {
	artifacts := studioArtifacts()
	issuer := &ticketIssuer{ticket: work.DownloadTicket{
		Method: "GET", URL: "https://objects.example/signed", ExpiresAt: time.Now().Add(time.Hour),
	}}
	core, _, _ := downloadCore(t, artifacts, work.SupportEditable, issuer)

	for _, artifact := range artifacts {
		result, err := core.DownloadArtifact(context.Background(), work.ArtifactDownloadInput{
			WorkID: "work-a", ArtifactKind: artifact.Kind, ArtifactSHA256: artifact.SHA256,
		})
		if err != nil {
			t.Fatalf("download %s: %v", artifact.Kind, err)
		}
		if result.Artifact.Kind != artifact.Kind || result.Artifact.SHA256 != artifact.SHA256 || result.Ticket.Method != "GET" {
			t.Fatalf("download result = %+v", result)
		}
	}
	if len(issuer.objectKeys) != 2 || issuer.objectKeys[0] != "owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/11111111111111111111111111111111" ||
		issuer.objectKeys[1] != "owners/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/22222222222222222222222222222222" {
		t.Fatalf("issued object keys = %v", issuer.objectKeys)
	}
}

func TestArtifactDownloadRejectsCrossWorkReplacementAndChangedMetadata(t *testing.T) {
	artifacts := studioArtifacts()
	issuer := &ticketIssuer{ticket: work.DownloadTicket{
		Method: "GET", URL: "https://objects.example/signed", ExpiresAt: time.Now().Add(time.Hour),
	}}
	core, _, _ := downloadCore(t, artifacts, work.SupportEditable, issuer)

	otherDigest := "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	_, err := core.DownloadArtifact(context.Background(), work.ArtifactDownloadInput{
		WorkID: "work-a", ArtifactKind: "project", ArtifactSHA256: otherDigest,
	})
	if !errors.Is(err, work.ErrAssetUnavailable) || len(issuer.objectKeys) != 0 {
		t.Fatalf("cross-work digest error=%v issued=%v", err, issuer.objectKeys)
	}

	zero := int64(0)
	artifacts[0].SizeBytes = &zero
	core, _, _ = downloadCore(t, artifacts, work.SupportEditable, issuer)
	_, err = core.DownloadArtifact(context.Background(), work.ArtifactDownloadInput{
		WorkID: "work-a", ArtifactKind: "project", ArtifactSHA256: artifacts[0].SHA256,
	})
	if !errors.Is(err, work.ErrAssetUnavailable) || len(issuer.objectKeys) != 0 {
		t.Fatalf("invalid metadata error=%v issued=%v", err, issuer.objectKeys)
	}
}

func TestArtifactDownloadRejectsDeletedWorkAndMissingProject(t *testing.T) {
	artifacts := studioArtifacts()
	issuer := &ticketIssuer{ticket: work.DownloadTicket{
		Method: "GET", URL: "https://objects.example/signed", ExpiresAt: time.Now().Add(time.Hour),
	}}
	core, repo, _ := downloadCore(t, artifacts, work.SupportEditable, issuer)
	if err := repo.Delete(context.Background(), "work-a"); err != nil {
		t.Fatal(err)
	}
	_, err := core.DownloadArtifact(context.Background(), work.ArtifactDownloadInput{
		WorkID: "work-a", ArtifactKind: "project", ArtifactSHA256: artifacts[0].SHA256,
	})
	if !errors.Is(err, work.ErrWorkNotFound) {
		t.Fatalf("deleted work error = %v", err)
	}

	core, _, _ = downloadCore(t, artifacts[1:], work.SupportUnknown, issuer)
	_, err = core.DownloadArtifact(context.Background(), work.ArtifactDownloadInput{
		WorkID: "work-a", ArtifactKind: "project", ArtifactSHA256: artifacts[0].SHA256,
	})
	if !errors.Is(err, work.ErrAssetUnavailable) {
		t.Fatalf("missing project error = %v", err)
	}
}

func TestArtifactDownloadRejectsUnavailableAndExpiredTickets(t *testing.T) {
	artifact := studioArtifacts()[0]
	issuer := &ticketIssuer{err: errors.New("iot unavailable")}
	core, _, _ := downloadCore(t, []work.ArtifactRef{artifact}, work.SupportEditable, issuer)
	input := work.ArtifactDownloadInput{WorkID: "work-a", ArtifactKind: "project", ArtifactSHA256: artifact.SHA256}
	if _, err := core.DownloadArtifact(context.Background(), input); !errors.Is(err, work.ErrAssetUnavailable) {
		t.Fatalf("unavailable ticket error = %v", err)
	}

	issuer.err = nil
	issuer.ticket = work.DownloadTicket{Method: "GET", URL: "https://objects.example/signed", ExpiresAt: time.Unix(1, 0)}
	if _, err := core.DownloadArtifact(context.Background(), input); !errors.Is(err, work.ErrAssetUnavailable) {
		t.Fatalf("expired ticket error = %v", err)
	}
}
