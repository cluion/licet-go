# licet-go

Go client for the [licet](https://licet.cluion.com) licensing and release service: device activation, offline license verification, device verification for your own servers, concurrent-use limits, signed self-updates, and a release tool.

[繁體中文](README.zh-TW.md)

## Install

```bash
go get github.com/cluion/licet-go
```

## Quick start

```go
import "github.com/cluion/licet-go"

c, err := licet.New(licet.Config{
	Server:      "https://licet.cluion.com",
	Product:     "your-product",
	CertKeys:    []string{"<certificate public key kid:base64>"},
	ReleaseKeys: []string{"<release public key kid:base64>"},
	StateDir:    stateDir, // stores the device token and certificate
	Version:     version,
})

// Activate once at install time (or licet.LicenseKey(key), c.StartLogin)
lic, err := c.Activate(ctx, licet.EnrollCode(code), hostname)

// Call at startup and once a day: verifies offline, renews the certificate when needed
lic, err = c.Check(ctx)

// Check for and apply an update, then restart the program
rel, err := c.CheckUpdate(ctx, "app", "stable", version)
err = c.ApplyUpdate(ctx, rel, exePath)
```

A full command-line example is in [`examples/demo`](examples/demo).

## Licensing

| Function | Purpose |
|---|---|
| `Activate` | Activate this machine with a license key (`LicenseKey`) or a one-time enrollment code (`EnrollCode`) |
| `StartLogin` / `Login.Wait` | Activate by confirming in the browser, without typing a key |
| `Check` | Verify the license; renews the certificate only when it is over a day old, and keeps a still-valid certificate when offline |
| `Current` | Verify offline only, never connects |
| `Refresh` | Renew the certificate now and report platform and version |
| `Deactivate` | Release this machine's seat |
| `Proof` | Get a one-time device proof for your own server (see "Product servers") |
| `NewOfflineRequest` / `ImportOffline` | Offline activation (see "Offline activation") |
| `Hold` | Take a concurrent-use lease (see "Concurrent use") |
| `License.Has` | Check whether the license includes a feature |

Certificates are valid for 30 days and never past the license expiry. If you call `Check` daily, the program keeps working for up to 30 days without reaching the service.

Errors fall into three groups:

- `licet.ErrNotActivated`: this machine is not activated yet.
- `*licet.Error`: the service refused the license; check `Code`, for example `license_expired`, `seats_exhausted` or `device_revoked`.
- `licet.ErrUnavailable`: the service could not be reached; keep using the current certificate.

If the clock was turned back (before the certificate was issued, or before the last time it was used), the `Code` is `clock_invalid`. Once the clock is fixed and the machine is online, `Check` recovers on its own.

## Product servers

If your product has its own server, let licet verify devices instead of managing enrollment yourself.

1. After activation the device calls `Proof` and sends the one-time proof to your server.
2. Your server checks it with `Verifier.Verify` and issues its own token to the device. From then on the device only talks to your server, so licet downtime does not affect it.
3. Set a "notify URL" on the product page of the licet admin. When a device is revoked or a license changes, licet POSTs `{"product":"…","devices":["dev_…"]}` to it; your server checks those devices with `Verifier.Status` and revokes its own token for the ones that are no longer active.
4. Also run `Verifier.Status` over all devices periodically (for example hourly) to catch missed notifications and expired licenses.

```go
// On the device
proof, err := c.Proof(ctx)

// On your server: create the key on the product page of the licet admin; keep it server-side only
v, err := licet.NewVerifier(licet.VerifierConfig{Server: "https://licet.cluion.com", Key: os.Getenv("LICET_SERVER_KEY")})
got, err := v.Verify(ctx, proof) // got.Device.ID, got.Device.Name, got.License
st, err := v.Status(ctx, deviceIDs) // st[id].Active; st[id].Code explains why not
```

- A proof is valid for 5 minutes and works once. The device's licet token never reaches your server.
- `Status` accepts up to `licet.MaxStatusDevices` (500) devices per call. Devices of other products come back as `not_found`.
- Notifications are not signed and anyone could forge one, so treat them only as a hint to check; always confirm with `Status`. Any 2xx response counts as delivered; on failure licet retries after 10 seconds and again after 1 minute.

## First install

"Add device" in the licet customer portal shows your product's install command template with the values filled in. Templates can use `{{server}}`, `{{product}}` and `{{code}}`, and can have a separate Windows version.

For products that require a license to download, the install command can fetch the latest release with the enrollment code. Downloading does not use up the code:

```bash
curl -fsSL -H "X-Licet-Enroll-Code: {{code}}" -o app {{server}}/v1/products/{{product}}/cli/latest/linux-amd64
```

Then call `Activate` with the same code. Add `?channel=beta` to get the beta release.

## Offline activation

For machines that can never reach the service:

1. The offline machine calls `NewOfflineRequest(name)` to produce a request text.
2. Someone with network access pastes it on the license page of the licet customer portal and gets a response text.
3. The offline machine calls `ImportOffline(response)`.

- Offline certificates last up to one year and never past the license expiry. Repeat the exchange before they expire.
- Revoking the device in the portal does not reach an offline machine; it stops working when the certificate expires.
- If the machine later goes online, `Check` replaces the certificate with a regular 30-day one.

## Concurrent use

When the license limits concurrent use, take a lease after startup and release it before exiting:

```go
lease, err := c.Hold(ctx) // Code is concurrency_exhausted when the limit is reached
if err != nil {
	return err
}
defer lease.Release(context.Background())
go func() {
	err := <-lease.Lost() // device revoked, or unreachable until the lease expired
	// tell the user and exit
}()
```

- Leases last 15 minutes and `Hold` renews them every 5 minutes in the background.
- If the program exits without releasing, the lease frees up within 15 minutes.
- Without a concurrent-use limit `Hold` always succeeds, so you can call it unconditionally.

## Updates

| Function | Purpose |
|---|---|
| `CheckUpdate` | Get the latest release on a channel (`stable` or `beta`), only if newer than the current version |
| `Download` | Download a platform file and check its size and SHA-256 |
| `ApplyUpdate` | Replace the running executable; the old one is kept as `<exe>.old` |
| `Platform` | Current platform name, for example `linux-amd64` |

## Publishing releases

CI signs the release manifest and uploads the files with `licet-release`:

```bash
go install github.com/cluion/licet-go/cmd/licet-release@latest
```

```bash
licet-release sign -key release.key -product app -component cli -version 1.2.3 -out release.envelope linux-amd64=dist/app-linux-amd64
```

```bash
LICET_CI_TOKEN=<CI token> licet-release publish -server https://licet.cluion.com -envelope release.envelope -channel beta linux-amd64=dist/app-linux-amd64
```

Keep the release private key in CI only. Create the CI token on the component page of the licet admin.

## Security model

- License certificates are signed by the service, release manifests by the publisher. Both use Ed25519 and are verified against the public keys embedded in your program.
- Only public keys ship with your program. A compromised server cannot forge certificates, push fake releases, or roll back to an older version.
- The machine ID is hashed with SHA-256 before it is sent.
- Server keys and CI tokens belong on your server or in CI, never in the program you ship to users.

## License

[MIT](LICENSE)
