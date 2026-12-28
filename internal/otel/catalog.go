package otel

// The catalog: the services the dataset is made of.
//
// **The shape is the OpenTelemetry demo's** ⇒ ⇒ — a gateway in front, an api
// behind it, a worker doing the slow work, a search service and a frontend
// ⇒ ⇒ ⇒ — because that is a topology a reader already knows ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ The names are the semantic conventions' ⇒ ⇒ — `host.name`,
// `cloud.provider`, `process.pid` ⇒ ⇒ ⇒ — because that is what the server
// types into its own columns ⇒ ⇒ ⇒ ⇒.
type serviceTemplate struct {
	// The name of the service — `service.name`.
	name string
	// The namespace — `service.namespace`.
	namespace string
	// The version — `service.version`.
	version string
	// The instance — `service.instance.id`.
	instance string
	// How much of the traffic this service has, relative to the others.
	weight int
	// The environment — `deployment.environment`.
	environment string
	// The database — `db.system`, when the service has one.
	database string
	// The thread — `thread.name`.
	thread string
	// How far this service's clock is off, in nanoseconds.
	//
	// **The clocks are not the same** ⇒ ⇒ — a real fleet's clocks drift, and
	// the records have to interleave the way they would ⇒ ⇒ ⇒.
	clockSkew int64

	host      hostTemplate
	container containerTemplate
	cloud     cloudTemplate
	process   processTemplate

	// The routes the service answers on.
	routes []route
	// The bodies of its records.
	bodies []string
	// The states of its state machine — the bones.
	states []string
	// What a person says about them — the skin.
	comments []string
	// The users it serves — a pool, so `user.id` has a high cardinality.
	users int
}

// A host — the machine the service runs on.
type hostTemplate struct {
	id        string
	name      string
	kind      string
	arch      string
	osName    string
	osType    string
	osVersion string
}

// A container — the thing the service is in.
type containerTemplate struct {
	id      string
	name    string
	image   string
	tags    string
	runtime string
}

// A cloud — where the machine is.
type cloudTemplate struct {
	provider string
	account  string
	region   string
	zone     string
}

// A process — the running program.
type processTemplate struct {
	pid            int
	executable     string
	commandLine    string
	runtime        string
	runtimeVersion string
}

// A route — one of the paths the service answers on.
type route struct {
	method string
	path   string
}

// The catalog itself.
//
// **Eight services** ⇒ ⇒ — the generator takes the first `--services` of
// them ⇒ ⇒ ⇒ — so the dataset can be five services or eight, and both are
// a topology a reader knows ⇒ ⇒ ⇒ ⇒.
var catalog = []serviceTemplate{
	{
		name:        "edge-gateway",
		namespace:   "shop",
		version:     "1.8.0",
		instance:    "6f3c1d90-edge-gateway-0",
		weight:      5,
		environment: "production",
		database:    "",
		thread:      "grpc-conn-7",
		clockSkew:   1_400_000,
		host: hostTemplate{
			id: "i-0edge001", name: "ip-10-0-3-17", kind: "t3.large",
			arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4",
		},
		container: containerTemplate{
			id: "c8a1e4b2", name: "edge-gateway", image: "registry.internal/edge-gateway",
			tags: "1.8.0", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1b",
		},
		process: processTemplate{
			pid: 41, executable: "edge-gateway", commandLine: "/usr/local/bin/edge-gateway --listen :8443",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"GET", "/api/v1/products"},
			{"GET", "/api/v1/products/{id}"},
			{"POST", "/api/v1/cart"},
			{"POST", "/api/v1/checkout"},
			{"GET", "/healthz"},
		},
		bodies: []string{
			"forwarded {{method}} {{route}} to checkout-api in {{ms}}ms",
			"routing {{method}} {{route}} with trace budget {{ms}}ms",
			"upstream checkout-api answered {{status}} for {{route}} in {{ms}}ms",
			"rate limit bucket for {{method}} {{route}} at 82% capacity",
			"request {{method}} {{route}} from user {{id}} closed with {{status}}",
		},
		states:   []string{"accepted", "routed", "forwarded", "completed"},
		comments: []string{"the budget was spent on the upstream call", "the retry came back clean"},
		users:    900,
	},
	{
		name:        "checkout-api",
		namespace:   "shop",
		version:     "2.4.1",
		instance:    "b21e7c55-checkout-api-1",
		weight:      4,
		environment: "production",
		database:    "postgresql",
		thread:      "worker-12",
		clockSkew:   -900_000,
		host: hostTemplate{
			id: "i-0check002", name: "ip-10-0-4-88", kind: "m6i.xlarge",
			arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4",
		},
		container: containerTemplate{
			id: "d92f6013", name: "checkout-api", image: "registry.internal/checkout-api",
			tags: "2.4.1", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1c",
		},
		process: processTemplate{
			pid: 77, executable: "checkout-api", commandLine: "/usr/local/bin/checkout-api --pool 64",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"POST", "/api/v1/orders"},
			{"GET", "/api/v1/orders/{id}"},
			{"POST", "/api/v1/orders/{id}/pay"},
			{"POST", "/api/v1/orders/{id}/cancel"},
			{"GET", "/api/v1/pricing"},
		},
		bodies: []string{
			"order placed for user {{id}} in {{ms}}ms",
			"payment authorization declined for user {{id}}",
			"order {{id}} paid with card ending {{status}}",
			"inventory reservation failed for order {{id}}",
			"pricing computed for {{route}} in {{ms}}ms",
		},
		states:   []string{"created", "reserved", "paid", "confirmed"},
		comments: []string{"the provider took longer than the budget", "the customer retried and it went through"},
		users:    1200,
	},
	{
		name:        "order-worker",
		namespace:   "shop",
		version:     "0.9.7",
		instance:    "e5a0f342-order-worker-0",
		weight:      3,
		environment: "production",
		database:    "redis",
		thread:      "worker-3",
		clockSkew:   2_300_000,
		host: hostTemplate{
			id: "i-0order003", name: "ip-10-0-6-12", kind: "c6i.2xlarge",
			arch: "amd64", osName: "Debian GNU/Linux", osType: "linux", osVersion: "12.7",
		},
		container: containerTemplate{
			id: "a13b77ce", name: "order-worker", image: "registry.internal/order-worker",
			tags: "0.9.7", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1a",
		},
		process: processTemplate{
			pid: 128, executable: "order-worker", commandLine: "/usr/local/bin/order-worker --queue orders --concurrency 16",
			runtime: "nodejs", runtimeVersion: "22.11.0",
		},
		routes: []route{
			{"POST", "/internal/orders/process"},
			{"POST", "/internal/orders/notify"},
			{"POST", "/internal/orders/reconcile"},
		},
		bodies: []string{
			"processed order {{id}} in {{ms}}ms",
			"enqueued notification for order {{id}}",
			"retrying order {{id}} after a lock timeout",
			"reconciled {{ms}} orders against the ledger",
			"queue depth reached 41 while draining order {{id}}",
		},
		states:   []string{"queued", "picked", "processed", "acked"},
		comments: []string{"the queue was backed up for a while", "the dead letter was replayed by hand"},
		users:    700,
	},
	{
		name:        "search-service",
		namespace:   "shop",
		version:     "3.1.2",
		instance:    "77bc04de-search-service-2",
		weight:      3,
		environment: "production",
		database:    "opensearch",
		thread:      "http-worker-5",
		clockSkew:   -2_100_000,
		host: hostTemplate{
			id: "i-0srch004", name: "ip-10-0-8-51", kind: "r6i.large",
			arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4",
		},
		container: containerTemplate{
			id: "f10d5a90", name: "search-service", image: "registry.internal/search-service",
			tags: "3.1.2", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1b",
		},
		process: processTemplate{
			pid: 203, executable: "search-service", commandLine: "/opt/search/bin/search-service --replicas 3",
			runtime: "java", runtimeVersion: "21.0.5",
		},
		routes: []route{
			{"GET", "/api/v1/search"},
			{"POST", "/api/v1/search/suggest"},
			{"GET", "/api/v1/search/facets"},
		},
		bodies: []string{
			"query for user {{id}} returned 24 hits in {{ms}}ms",
			"suggestion list rebuilt for {{route}} in {{ms}}ms",
			"facet computation over 12k documents took {{ms}}ms",
			"index segment merged, took {{ms}}ms",
			"shard 3 was slow for {{route}}: {{ms}}ms",
		},
		states:   []string{"received", "parsed", "executed", "answered"},
		comments: []string{"a cold shard made it slow", "the query planner was rewritten overnight"},
		users:    1500,
	},
	{
		name:        "web-frontend",
		namespace:   "shop",
		version:     "5.0.0",
		instance:    "a03f9c17-web-frontend-0",
		weight:      4,
		environment: "production",
		database:    "",
		thread:      "http-worker-2",
		clockSkew:   600_000,
		host: hostTemplate{
			id: "i-0web005", name: "ip-10-0-9-14", kind: "t3.medium",
			arch: "amd64", osName: "Alpine Linux", osType: "linux", osVersion: "3.20.3",
		},
		container: containerTemplate{
			id: "b7c8d2ef", name: "web-frontend", image: "registry.internal/web-frontend",
			tags: "5.0.0", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1c",
		},
		process: processTemplate{
			pid: 31, executable: "web-frontend", commandLine: "/usr/local/bin/web-frontend --port 3000",
			runtime: "nodejs", runtimeVersion: "22.11.0",
		},
		routes: []route{
			{"GET", "/"},
			{"GET", "/products"},
			{"GET", "/products/{id}"},
			{"GET", "/cart"},
			{"GET", "/checkout"},
		},
		bodies: []string{
			"rendered {{route}} for user {{id}} in {{ms}}ms",
			"client aborted the request for {{route}}",
			"static asset served for {{route}}",
			"page view recorded for user {{id}}",
			"the client sent a bad referrer on {{route}}",
		},
		states:   []string{"rendered", "hydrated", "interacted", "left"},
		comments: []string{"the client was on a slow network", "the experiment was not applied"},
		users:    2000,
	},
	{
		name:        "payment-gateway",
		namespace:   "shop",
		version:     "1.2.9",
		instance:    "c95e2a60-payment-gateway-1",
		weight:      2,
		environment: "production",
		database:    "postgresql",
		thread:      "http-worker-9",
		clockSkew:   3_100_000,
		host: hostTemplate{
			id: "i-0pay006", name: "ip-10-0-2-77", kind: "m6a.large",
			arch: "arm64", osName: "Ubuntu", osType: "linux", osVersion: "24.04.1",
		},
		container: containerTemplate{
			id: "e4412f88", name: "payment-gateway", image: "registry.internal/payment-gateway",
			tags: "1.2.9", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1a",
		},
		process: processTemplate{
			pid: 59, executable: "payment-gateway", commandLine: "/usr/local/bin/payment-gateway --tls",
			runtime: "rust", runtimeVersion: "1.84.0",
		},
		routes: []route{
			{"POST", "/payments/authorize"},
			{"POST", "/payments/capture"},
			{"POST", "/payments/refund"},
			{"GET", "/payments/{id}"},
		},
		bodies: []string{
			"authorized {{ms}} for user {{id}}",
			"the acquirer answered {{status}} after {{ms}}ms",
			"captured the payment for user {{id}}",
			"refund was refused by the issuer",
			"the 3-D Secure step took {{ms}}ms",
		},
		states:   []string{"initiated", "authorized", "captured", "settled"},
		comments: []string{"the acquirer had an outage", "the issuer needed a second try"},
		users:    800,
	},
	{
		name:        "notification-service",
		namespace:   "shop",
		version:     "0.6.3",
		instance:    "3b8d1f45-notification-service-0",
		weight:      2,
		environment: "staging",
		database:    "postgresql",
		thread:      "worker-1",
		clockSkew:   -3_400_000,
		host: hostTemplate{
			id: "i-0noti007", name: "ip-10-0-7-90", kind: "t3.small",
			arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4",
		},
		container: containerTemplate{
			id: "9a0e3b71", name: "notification-service", image: "registry.internal/notification-service",
			tags: "0.6.3", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1b",
		},
		process: processTemplate{
			pid: 94, executable: "notification-service", commandLine: "/usr/local/bin/notification-service --channel email,sms",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"POST", "/internal/notify/email"},
			{"POST", "/internal/notify/sms"},
			{"POST", "/internal/notify/push"},
		},
		bodies: []string{
			"sent an email to user {{id}} in {{ms}}ms",
			"the sms provider answered {{status}}",
			"push notification queued for user {{id}}",
			"bounced message for user {{id}}",
			"the template rendered in {{ms}}ms",
		},
		states:   []string{"queued", "rendered", "sent", "delivered"},
		comments: []string{"the provider's rate limit was reached", "the address was wrong"},
		users:    600,
	},
	{
		name:        "inventory-service",
		namespace:   "shop",
		version:     "1.0.5",
		instance:    "5f2c8b73-inventory-service-2",
		weight:      2,
		environment: "production",
		database:    "postgresql",
		thread:      "http-worker-4",
		clockSkew:   800_000,
		host: hostTemplate{
			id: "i-0inve008", name: "ip-10-0-5-33", kind: "m6i.large",
			arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4",
		},
		container: containerTemplate{
			id: "c73a5b04", name: "inventory-service", image: "registry.internal/inventory-service",
			tags: "1.0.5", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1c",
		},
		process: processTemplate{
			pid: 141, executable: "inventory-service", commandLine: "/usr/local/bin/inventory-service",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"GET", "/api/v1/stock/{sku}"},
			{"POST", "/api/v1/stock/reserve"},
			{"POST", "/api/v1/stock/release"},
		},
		bodies: []string{
			"reserved {{ms}} units of the sku",
			"stock level for the sku is low",
			"released the reservation of user {{id}}",
			"the warehouse sync took {{ms}}ms",
			"the sku is out of stock",
		},
		states:   []string{"read", "reserved", "committed", "released"},
		comments: []string{"the count was off by three", "the warehouse feed was stale"},
		users:    500,
	},
}
