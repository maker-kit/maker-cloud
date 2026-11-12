# Community curated inspiration v1

This pack adds 33 image-only inspiration entries to the local community catalog. It complements the four editable projects imported from `desktop-studio/example/proj/`; it does not replace or modify those projects.

## Content boundary

- Every item is an independent Cleveland Museum of Art Open Access object with `share_license_status=CC0` in the official API response.
- `manifest.json` records the original title, creator attribution (or an explicit uncredited marker), object page, CC0 1.0 URL/version, download date, exact byte size, decoded dimensions, SHA-256, and modification statement for each file.
- The downloaded official `web` JPEG is stored unchanged under `assets/`. Files are not hot-linked, cropped, recolored, or presented as Cavo originals.
- Entries use `support=inspiration`, `media_kind=image`, and a `thumbnail` artifact only. They intentionally have no `project` artifact and must not offer an editable-project action.

The 33 items are balanced across four existing Studio themes: eight furniture studies, eight glass studies, eight pattern/textile studies, and nine ornamental drawing or print studies.

## Validation and import

Run from `services/community/`:

```sh
COMMUNITY_SEED_CURATED_MANIFEST=seed/curated-v1/manifest.json \
COMMUNITY_SEED_DRY_RUN=1 \
go run ./cmd/community-seed
```

Dry-run performs no network or account operation. It rejects absolute or escaping paths, unsupported MIME types, missing provenance, duplicate slugs/titles/sources, files over 4 MiB, size or SHA-256 mismatches, dimension mismatches, and images that macOS ImageIO cannot fully decode.

To import into a metadata-capable service, provide the seed account through environment variables as documented in `deploy/README-demo.md`, replace `COMMUNITY_SEED_DRY_RUN=1` with the live account variables, and keep `COMMUNITY_SEED_CURATED_MANIFEST` set. The importer first converges on exact title, description, and thumbnail digest, so repeat runs do not create duplicates. New imports use a deterministic `client_publish_id`, a structured category and source attribution, and the strict thumbnail-only inspiration shape; the server verifies the object before writing the Work. The currently running legacy demo image does not support this new shape and must not be used for another live import until its separately authorized service-only deployment.

Verify that the exact pack is already present without a token or any write:

```sh
COMMUNITY_SEED_CURATED_MANIFEST=seed/curated-v1/manifest.json \
COMMUNITY_SEED_VERIFY_ONLY=1 \
go run ./cmd/community-seed
```

Read-only runtime audit:

```sh
COMMUNITY_SEED_AUDIT_ONLY=1 go run ./cmd/community-seed
```

The audit discovers the live MCP tools, reads every page and detail, renews download tickets for stable object references, checks declared size and SHA-256, and fully decodes thumbnails. It does not publish, update, delete, or create an account.
