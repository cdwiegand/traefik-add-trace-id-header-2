module github.com/cdwiegand/traefik-add-trace-id-header-2/integration

go 1.26.0

replace github.com/cdwiegand/traefik-add-trace-id-header-2 => ../

require (
	github.com/cdwiegand/traefik-add-trace-id-header-2 v0.0.0-00010101000000-000000000000
	github.com/quic-go/quic-go v0.67.0
	github.com/traefik/yaegi v0.16.3
)

require (
	github.com/quic-go/qpack v0.6.0 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)
