# licet-go

Go client for the [licet](https://licet.cluion.com) licensing and release service: device activation, offline license verification, and signed self-updates.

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

lic, err := c.Current()                                       // verify offline
lic, err = c.Activate(ctx, licet.LicenseKey(key), hostname)   // or licet.EnrollCode(code)
login, err := c.StartLogin(ctx, hostname)                     // bind to an account: show login.URL
lic, err = login.Wait(ctx)
lic, err = c.Refresh(ctx)                                     // renew the certificate (daily is fine)
rel, err := c.CheckUpdate(ctx, "app", "stable", version)      // nil when already up to date
err = c.ApplyUpdate(ctx, rel, exePath)                        // restart the program afterwards
```

A full command-line example is in [`examples/demo`](examples/demo).

## Licensing

| Function | Purpose |
|---|---|
| `Activate` | Activate this machine with a license key (`LicenseKey`) or a one-time enrollment code (`EnrollCode`) |
| `StartLogin` / `Login.Wait` | Activate by confirming in the browser, without typing a key |
| `Current` | Verify the stored certificate offline |
| `Refresh` | Renew the certificate and report platform and version |
| `Deactivate` | Release this machine's seat |
| `License.Has` | Check whether the license includes a feature |

Errors fall into three groups:

- `licet.ErrNotActivated`: this machine is not activated yet.
- `*licet.Error`: the service refused the license; check `Code`, for example `license_expired` or `seats_exhausted`.
- `licet.ErrUnavailable`: the service could not be reached; keep using the current certificate.

## Updates

| Function | Purpose |
|---|---|
| `CheckUpdate` | Get the latest release on a channel (`stable` or `beta`), only if newer than the current version |
| `Download` | Download a platform file and check its size and SHA-256 |
| `ApplyUpdate` | Replace the running executable; the old one is kept as `<exe>.old` |
| `Platform` | Current platform name, for example `linux-amd64` |

## Security model

- License certificates are signed by the service, release manifests by the publisher. Both use Ed25519 and are verified against the public keys embedded in your program.
- Only public keys ship with your program. A compromised server cannot forge certificates, push fake releases, or roll back to an older version.
- The machine ID is hashed with SHA-256 before it is sent.

## License

[MIT](LICENSE)
