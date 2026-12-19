# Run registry operations as a short-lived worker

Use one Go command for local and pipeline execution. Each invocation owns its command tree, output streams and cancellation context.
This lets native platform jobs stop cleanly and keeps processing independent of the static website.

The public registry owns product definitions and the wire format. Only reviewed metadata belongs in a publication.
Keep downloaded installers, transient credentials and operational diagnostics out of source control and public metadata.
