# Changelog

The Go SDK's changes that an application can notice. The module is pre-1.0: see [*Versioning & stability*](README.md#versioning--stability).

## Unreleased

### AI: the contract (phase 6.0, 2026-12-22)

The shapes of 0.2 were a starting point, and nothing ever answered them. They are replaced, and from here on they are frozen: things may be added, and nothing removed or renamed.

- **Removed:** `ChatRequest.Model`. An application never names a model.
- **Added to `ChatRequest`:** `Privacy`, whose zero value is `Private`, and `Depth`, which every request must state.
- **Changed:** `Message.Role` is a `Role`, with constants. Untyped string literals still compile.
- **Added to `ChatResponse`:** `Served`, which says where the content went, `Depth` and `Usage`.
- **New, optional:** `AITasksOf` (`Submit`, `Result`, `Cancel`), `AIStatusOf`, `StreamSummaryOf`, `AIRetryAfter`. `AIAPI` still has its two methods, so an application's fake keeps compiling.
- **New errors:** `ErrAIStarting`, `ErrAIAsleep`, `ErrAIPending`, `ErrAIHeld`, `ErrAIRefused`, `ErrAIFailed`, `ErrAIGone`, `ErrAIBadRequest`, `ErrAIUnavailable`.
- **Changed text:** `ErrTooLarge` now reads "farcast: over the size limit", because AI uses it too. Compare with `errors.Is`.
- `AI()` reads `FARCAST_AI_*`. No instance sets them yet, so it still answers `ErrNotImplemented`.
