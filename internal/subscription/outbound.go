package subscription

import "encoding/json"

// Outbound is a sing-box proxy outbound produced from a share link.
// Field order follows the reference config so golden files stay readable.
type Outbound struct {
	Type        string     `json:"type"`
	Tag         string     `json:"tag"`
	Server      string     `json:"server"`
	ServerPort  int        `json:"server_port,omitempty"`
	ServerPorts []string   `json:"server_ports,omitempty"`       // hysteria2 port hopping, "a:b"
	Version     string     `json:"version,omitempty"`            // socks: "5"
	Username    string     `json:"username,omitempty"`           // socks
	Method      string     `json:"method,omitempty"`             // shadowsocks
	Password    string     `json:"password,omitempty"`           // hysteria2, socks, shadowsocks, trojan, tuic
	Plugin      string     `json:"plugin,omitempty"`             // shadowsocks
	PluginOpts  string     `json:"plugin_opts,omitempty"`        // shadowsocks
	UUID        string     `json:"uuid,omitempty"`               // vless, vmess, tuic
	Flow        string     `json:"flow,omitempty"`               // vless
	Security    string     `json:"security,omitempty"`           // vmess cipher
	AlterID     int        `json:"alter_id,omitempty"`           // vmess
	Congestion  string     `json:"congestion_control,omitempty"` // tuic
	UDPRelay    string     `json:"udp_relay_mode,omitempty"`     // tuic
	Obfs        *Obfs      `json:"obfs,omitempty"`               // hysteria2
	TLS         *TLS       `json:"tls,omitempty"`
	Transport   *Transport `json:"transport,omitempty"` // vless
	// Xray: the Xray outbound for transports sing-box lacks (xray.go);
	// the fields above are then only for display.
	Xray json.RawMessage `json:"xray,omitempty"`
	// XrayOnly: sing-box can't run it (XHTTP, VLESS Encryption…)
	XrayOnly *bool `json:"xray_only,omitempty"`
}

type Obfs struct {
	Type          string `json:"type"` // salamander, gecko
	Password      string `json:"password"`
	MinPacketSize int    `json:"min_packet_size,omitempty"` // gecko
	MaxPacketSize int    `json:"max_packet_size,omitempty"`
}

type TLS struct {
	Enabled    bool     `json:"enabled"`
	ServerName string   `json:"server_name,omitempty"`
	Insecure   bool     `json:"insecure,omitempty"`
	ALPN       []string `json:"alpn,omitempty"`
	UTLS       *UTLS    `json:"utls,omitempty"`
	Reality    *Reality `json:"reality,omitempty"`
}

type UTLS struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type Reality struct {
	Enabled   bool   `json:"enabled"`
	PublicKey string `json:"public_key"`
	ShortID   string `json:"short_id,omitempty"`
}

// Transport covers the V2Ray transports sing-box supports.
type Transport struct {
	Type                string            `json:"type"`
	Host                any               `json:"host,omitempty"` // string (httpupgrade) or []string (http)
	Path                string            `json:"path,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	ServiceName         string            `json:"service_name,omitempty"`
	MaxEarlyData        int               `json:"max_early_data,omitempty"`
	EarlyDataHeaderName string            `json:"early_data_header_name,omitempty"`
}
