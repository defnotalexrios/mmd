# HTTP Test Files

This directory contains `.http` files for manual API testing using the [REST Client](https://marketplace.visualstudio.com/items?itemName=humao.rest-client) extension for VS Code or similar tools.

## Quick Start

1. **Install REST Client extension** in VS Code:
   - Search for "REST Client" by Huachao Mao
   - Or use any tool that supports `.http` files (IntelliJ, httpie, etc.)

2. **Start the server**:
   ```bash
   mise run run
   ```

3. **Run requests**:
   - Open any `.http` file
   - Click "Send Request" above any request
   - Or use keyboard shortcut `Ctrl+Alt+R` (Windows/Linux) or `Cmd+Alt+R` (Mac)

## Files

| File | Purpose |
|------|---------|
| `api.http` | Main API endpoints (segmentations, pagination, versioning) |
| `health.http` | Health check endpoints |
| `metrics.http` | Prometheus metrics and pprof profiles |

## Environment Variables

REST Client supports environment variables. Create `.vscode/settings.json`:

```json
{
  "rest-client.environmentVariables": {
    "$shared": {
      "baseUrl": "http://localhost:8080"
    },
    "local": {
      "baseUrl": "http://localhost:8080"
    },
    "production": {
      "baseUrl": "https://api.example.com"
    }
  }
}
```

## Common Test Scenarios

### Test API Versioning
```bash
# Default version
curl http://localhost:8080/users/1/segmentations

# Explicit v1
curl -H "Accept: application/vnd.memed.v1+json" \
  http://localhost:8080/users/1/segmentations

# Unsupported version (returns 406)
curl -H "Accept: application/vnd.memed.v99+json" \
  http://localhost:8080/users/1/segmentations
```

### Health Checks
```bash
# Health checks
curl http://localhost:8080/health/live
curl http://localhost:8080/health/ready
```

## Request Variables

Some requests use variables that you'll be prompted for:
- `{{cursor}}`: Paste the `next_cursor` value from a pagination response

## Tips

- **Save responses**: Click "Save Response Body" to save JSON responses
- **View history**: Use REST Client's request history to replay previous requests
- **Keyboard shortcuts**: 
  - `Ctrl+Alt+R` / `Cmd+Alt+R`: Send request
  - `Ctrl+Alt+C` / `Cmd+Alt+C`: Cancel request
