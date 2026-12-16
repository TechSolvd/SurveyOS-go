# Employee workspace

Serve the contents of `web/dist` at the same origin as the API. The sign-in
link opens the backend route `/auth/login`. The browser holds no identity provider
credentials or tokens. Its only session material is the HttpOnly
cookie managed by the server and the in-memory CSRF token from `/api/v1/me`.

From this directory, use the repository's mise versions and the committed
lockfile. Install the build tools and dependencies before going offline.

```sh
mise exec -- sfw npm ci --ignore-scripts --no-audit --no-fund
mise exec -- npm run generate
mise exec -- npm run check
mise exec -- npm test
mise exec -- npm run build
```

After changing [OpenAPI](../api/openapi.yaml), commit the regenerated
`src/api.gen.ts` with the specification. The root verification checks drift.

## Browser checks

Build first. With Chromium installed, run the pinned Playwright runner
against the production bundle. The following command uses system Chromium.

```sh
PLAYWRIGHT_CHROMIUM_EXECUTABLE=/usr/bin/chromium mise exec -- npm run test:browser
```

Omit the variable if the matching Playwright Chromium build is already
provisioned. Playwright starts a Go test server on loopback port 4173. It
serves the built assets with the application headers and verifies Origin on
logout and role replacement. The tests
intercept reads with synthetic office data at 360 and 1280 pixels and
exercise keyboard navigation, office permissions and sign-out. They do
not contact Kinde or exercise the database.

## Office tools

Each office exposes only its granted tools. Administrators can edit an
existing membership, including an ended one. A provisioned member without
roles can be granted access or have the membership ended. Removing every role requires
explicit confirmation. A conflict keeps the draft and prompts the operator
to review current roles before resubmitting. After a timeout, use **Retry
update** in the same editor to resend the original command and key. A throttled
request keeps that key and waits for the server retry interval.
Auditors see the most recent 25 events in the selected office. The API
checks authorization for every read and write.

## Private documents

Open a project and choose an authorized category under **Private documents**.
The summary counts all visible versions. Billing staff can also open a project
by UUID in **Billing documents**, without requiring access to the work queue.
Use **New document** for a titled record or **Add version** to retain its
history. A pending or rejected replacement leaves earlier ready versions
available. If a request times out, return to the same document category or
storage settings and choose **Retry**. The employee workspace keeps the original
input, operation key and version in memory across navigation. Reloading the tab,
changing sessions or signing out clears this information. Check the latest
history before submitting again after a reload. A conflict requires review
of current values before applying a draft to the latest version.

While an outcome is unknown, new changes in that category or storage panel
stay locked. If the service is unavailable, wait for recovery and retry the
same request. You can still download authorized ready versions.

System administrators can open **Manage storage** to add a backend, check
connectivity, enable it, change the primary, replace credentials and migrate
existing files. S3 credentials are write-only. Closing settings discards
an unsent draft. Credentials submitted in an unresolved request remain in
workspace memory even after settings close, until a definitive response,
page reload or session end. They stay out of browser storage, query keys
and mutation variables.
The UI polls running migrations and pending scans every five seconds while
the view is active. **Refresh** requests the latest authorized state.

Each backend shows version references, pending uploads, recent integrity
results and orphan counts. Check the list of blockers before retirement.
A disabled backend can retire once it has no remaining references, uploads
or unfinished migrations. Retirement leaves objects in place. Follow the
storage runbook for discrepancies and retention review.
