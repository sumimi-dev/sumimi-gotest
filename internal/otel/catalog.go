package otel

// The catalog: the services, the calls they make, and everything a service
// says about itself.
//
// **The shape is a shop's** ⇒ ⇒ — a storefront in front, a gateway behind it,
// a checkout that charges, a payment that talks to the bank, a worker that
// writes, a search that reads, a stockroom and a notice board ⇒ ⇒ ⇒ — because
// that is a topology a reader already knows ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The calls are the point** ⇒ ⇒ — every service says which services it
// calls and how often ⇒ ⇒ ⇒ — because a request is a walk over those calls
// ⇒ ⇒ ⇒ ⇒ — and a walk has a shape (a checkout request reaches the payment
// service, a browse request does not) ⇒ ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ The names are the semantic conventions' ⇒ ⇒ — `host.name`,
// `cloud.provider`, `process.pid` ⇒ ⇒ ⇒ — because that is what the server
// types into its own columns ⇒ ⇒ ⇒ ⇒.
type serviceTemplate struct {
	// The name of the service — `service.name`.
	name string
	// The instance of the service — `service.instance.id`, when the whole
	// service is one instance (the metrics are the fleet's view).
	instance string
	// The namespace — `service.namespace`.
	namespace string
	// The version — `service.version`.
	version string
	// How much of the traffic starts here, relative to the others.
	//
	// **Only the services a customer can knock on carry it** ⇒ ⇒ — the rest
	// are reached through the calls ⇒ ⇒ ⇒.
	weight int
	// Whether a request may start here.
	entry bool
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

	// The machines the service runs on — a pod lands on one of them.
	hosts []hostTemplate
	// The container — the thing the service is in.
	container containerTemplate
	// The cloud — where the machines are.
	cloud cloudTemplate
	// The process — the running program.
	process processTemplate

	// The routes the service answers on — each one belongs to a key.
	routes []route
	// The bodies of its records — what it says when it takes a request.
	bodies []string
	// The failures — what it says when the request breaks here.
	failures []string
	// The upstream failures — what it says when the service below broke.
	upstream []string
	// The causes — the words a failure has.
	causes []string
	// **The exceptions** ⇒ ⇒ — the kind of exception each cause is ⇒ ⇒ ⇒ —
	// because a real instrumentation reports the type of the thing that
	// broke, and not only the words about it ⇒ ⇒ ⇒ ⇒.
	exceptions []string
	// **The timeouts** ⇒ ⇒ — what it says when the call did not come back
	// in time ⇒ ⇒ ⇒.
	timeouts []string
	// The background — what the service says when no request is around.
	background []string
	// The state this service's hop reaches — the bone of the record.
	state string
	// The state it does not reach, when it breaks — the bone of a failure.
	failedState string
	// The comment this service's hop carries — the skin.
	comment string
	// The ends — the ways a request stops here.
	ends []behavior
	// The calls — the services this one calls next.
	calls []call
	// The users it serves — a pool, so `user.id` has a high cardinality.
	users int
	// The base duration of a hop, in milliseconds.
	baseMillis int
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
//
// **The key is the kind of customer action** ⇒ ⇒ — a browse or a checkout
// ⇒ ⇒ ⇒ — because the same service answers different paths for different
// reasons, and the next hop depends on which one it was ⇒ ⇒ ⇒ ⇒.
type route struct {
	method string
	path   string
	key    string
}

// A call — **the service this one calls next**.
//
// **The probability is per thousand of the requests that arrive here** ⇒ ⇒ —
// so a reader can see how often the call is made ⇒ ⇒ ⇒ — and the rest of
// the probability is the request stopping here ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The key is the kind of customer action** ⇒ ⇒ — a browse goes to the
// search, a checkout goes to the checkout API ⇒ ⇒ ⇒ ⇒.
type call struct {
	// The name of the service called.
	to string
	// How often, per thousand.
	p int
	// The key it belongs to — empty means every key.
	key string
	// The key the called service sees — the kind of work it is given.
	toKey string
}

// A behavior — a way a request stops at this service.
//
// **A request that stops here is not a failure** ⇒ ⇒ — it is a cache hit, a
// rate limit, a route that is not there ⇒ ⇒ ⇒ — and it says so in the body
// ⇒ ⇒ ⇒ ⇒.
type behavior struct {
	// How often, per thousand.
	p int
	// The key it belongs to — empty means every key.
	key string
	// The body it says.
	body string
	// The status it answers with.
	status int
	// The severity it answers with.
	severity string
	// The state the request is in when it stops here.
	state string
	// The comment it carries.
	comment string
}

// The keys — the kinds of customer action.
const (
	keyBrowse   = "browse"
	keyCheckout = "checkout"
)

// The SDKs — **the OpenTelemetry SDK each service's telemetry comes from** ⇒ ⇒
//
// ⇒ ⇒ **The language is the service's own** ⇒ ⇒ — a Go service's telemetry
// was made by the Go SDK, a Java service's by the Java one ⇒ ⇒ ⇒ — because a
// resource says who wrote it, and the writer is the SDK ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The version is the SDK's own** ⇒ ⇒ — and it is the same for every
// resource of the same service ⇒ ⇒ ⇒ — because one service runs one SDK ⇒
// ⇒ ⇒ ⇒.
var sdkVersions = map[string]string{
	"go":     "1.34.0",
	"nodejs": "2.0.0",
	"java":   "1.44.1",
	"rust":   "0.27.0",
}

// The name every SDK calls itself — the standard's own word ⇒ ⇒.
const sdkName = "opentelemetry"

// sdkOf: **the SDK a service's telemetry comes from** — the language and the
// version.
//
// ⇒ ⇒ **The language is the process' own runtime** ⇒ ⇒ — the service runs on
// one language, and the SDK that instruments it is that language's ⇒ ⇒ ⇒.
func sdkOf(service serviceTemplate) (string, string) {
	language := service.process.runtime
	if language == "" {
		language = "go"
	}
	version, there := sdkVersions[language]
	if !there {
		version = "1.0.0"
	}
	return language, version
}

// The catalog itself.
//
// **Eight services** ⇒ ⇒ — the generator takes the first `--services` of
// them ⇒ ⇒ ⇒ — so the dataset can be six services or eight, and both are a
// topology a reader knows ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The order is the order of the shop** ⇒ ⇒ — the storefront, the
// gateway, the checkout, the search, the payment and the worker are the shop;
// the stockroom and the notice board are its back rooms ⇒ ⇒ ⇒ — so a shorter
// dataset keeps the shop and drops the back rooms ⇒ ⇒ ⇒ ⇒.
var catalog = []serviceTemplate{
	{
		name:        "web-frontend",
		instance:    "6f3c1d90-web-frontend-0",
		namespace:   "shop",
		version:     "5.0.0",
		weight:      10,
		entry:       true,
		environment: "production",
		thread:      "http-worker-2",
		clockSkew:   600_000,
		users:       2000,
		baseMillis:  42,
		state:       "received",
		failedState: "not_received",
		comment:     "the customer was on the storefront",
		hosts: []hostTemplate{
			{id: "i-0web005a", name: "ip-10-0-9-14", kind: "t3.medium", arch: "amd64", osName: "Alpine Linux", osType: "linux", osVersion: "3.20.3"},
			{id: "i-0web005b", name: "ip-10-0-9-22", kind: "t3.medium", arch: "amd64", osName: "Alpine Linux", osType: "linux", osVersion: "3.20.3"},
		},
		container: containerTemplate{
			id: "c8a1e4b2", name: "web-frontend", image: "registry.internal/web-frontend",
			tags: "5.0.0", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1c",
		},
		process: processTemplate{
			executable: "web-frontend", commandLine: "/usr/local/bin/web-frontend --port 3000",
			runtime: "nodejs", runtimeVersion: "22.11.0",
		},
		routes: []route{
			{"GET", "/", keyBrowse},
			{"GET", "/products", keyBrowse},
			{"GET", "/products/{id}", keyBrowse},
			{"GET", "/cart", keyBrowse},
			{"POST", "/checkout", keyCheckout},
		},
		bodies: []string{
			"serving {{route}} to {{user}} in {{ms}}ms",
			"rendered {{route}} for {{user}} in {{ms}}ms",
			"the page for {{route}} was built in {{ms}}ms",
		},
		failures: []string{
			"the render of {{route}} failed for {{user}}: {{cause}}",
		},
		upstream: []string{
			"{{route}} could not be served for {{user}}: {{cause}}",
		},
		causes: []string{
			"the template engine gave up",
			"the asset was missing",
			"the session had expired",
		},
		exceptions: []string{
			"TemplateError",
			"AssetNotFoundError",
			"SessionExpiredError",
		},
		timeouts: []string{
			"the page for {{user}} did not come back in time",
		},
		background: []string{
			"the health check passed in {{ms}}ms",
			"the build finished and the assets were published",
			"the session store was swept",
		},
		ends: []behavior{
			{p: 250, key: keyBrowse, body: "serving {{route}} to {{user}} from the edge cache", status: 200, severity: "INFO", state: "cached", comment: "the answer came from the edge cache"},
			{p: 250, key: keyCheckout, body: "the customer left {{route}} with an empty basket", status: 200, severity: "INFO", state: "abandoned", comment: "the customer went away"},
		},
		calls: []call{{to: "edge-gateway", p: 750}},
	},
	{
		name:        "edge-gateway",
		instance:    "a71b4e20-edge-gateway-0",
		namespace:   "shop",
		version:     "1.8.0",
		weight:      2,
		entry:       true,
		environment: "production",
		thread:      "grpc-conn-7",
		clockSkew:   1_400_000,
		users:       900,
		baseMillis:  26,
		state:       "routed",
		failedState: "not_routed",
		comment:     "the request went downstream",
		hosts: []hostTemplate{
			{id: "i-0edge001a", name: "ip-10-0-3-17", kind: "t3.large", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
			{id: "i-0edge001b", name: "ip-10-0-3-29", kind: "t3.large", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
		},
		container: containerTemplate{
			id: "d3f0917c", name: "edge-gateway", image: "registry.internal/edge-gateway",
			tags: "1.8.0", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1b",
		},
		process: processTemplate{
			executable: "edge-gateway", commandLine: "/usr/local/bin/edge-gateway --listen :8443",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"GET", "/api/v1/products", keyBrowse},
			{"GET", "/api/v1/products/{id}", keyBrowse},
			{"POST", "/api/v1/cart", keyBrowse},
			{"POST", "/api/v1/checkout", keyCheckout},
			{"GET", "/healthz", keyBrowse},
		},
		bodies: []string{
			"forwarding {{method}} {{route}} to {{callee}} in {{ms}}ms",
			"routing {{method}} {{route}} for {{user}}",
			"the upstream {{callee}} answered {{status}} for {{method}} {{route}}",
		},
		failures: []string{
			"{{method}} {{route}} could not be routed: {{cause}}",
		},
		upstream: []string{
			"{{method}} {{route}} failed because {{callee}} did not answer: {{cause}}",
		},
		causes: []string{
			"the connection was reset",
			"the upstream was not reachable",
			"the certificate had expired",
		},
		exceptions: []string{
			"ConnectionResetError",
			"UpstreamUnreachableError",
			"CertificateExpiredError",
		},
		timeouts: []string{
			"the upstream of {{method}} {{route}} did not answer in time",
		},
		background: []string{
			"the health check passed in {{ms}}ms",
			"the route table was reloaded",
			"the connection pool was drained",
		},
		ends: []behavior{
			{p: 30, body: "rejecting {{method}} {{route}} for {{user}}: the rate limit is full", status: 429, severity: "WARN", state: "throttled", comment: "the rate limit said no"},
			// ⇒ ⇒ **A request that found no route is a warning** ⇒ ⇒ — the
			// status says 404, and a status below 400 belongs to an ordinary
			// answer ⇒ ⇒ ⇒.
			{p: 70, body: "no route for {{method}} {{route}}", status: 404, severity: "WARN", state: "not_found", comment: "the route was not there"},
		},
		calls: []call{
			{to: "search-service", p: 750, key: keyBrowse, toKey: keyBrowse},
			{to: "checkout-api", p: 900, key: keyCheckout, toKey: keyCheckout},
		},
	},
	{
		name:        "checkout-api",
		instance:    "b21e7c55-checkout-api-0",
		namespace:   "shop",
		version:     "2.4.1",
		environment: "production",
		database:    "postgresql",
		thread:      "worker-12",
		clockSkew:   -900_000,
		users:       1200,
		baseMillis:  64,
		state:       "placed",
		failedState: "not_placed",
		comment:     "the order was written",
		hosts: []hostTemplate{
			{id: "i-0check002a", name: "ip-10-0-4-88", kind: "m6i.xlarge", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
			{id: "i-0check002b", name: "ip-10-0-4-91", kind: "m6i.xlarge", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
		},
		container: containerTemplate{
			id: "b21e7c55", name: "checkout-api", image: "registry.internal/checkout-api",
			tags: "2.4.1", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1c",
		},
		process: processTemplate{
			executable: "checkout-api", commandLine: "/usr/local/bin/checkout-api --pool 64",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"POST", "/api/v1/orders", keyCheckout},
			{"GET", "/api/v1/orders/{id}", keyCheckout},
			{"POST", "/api/v1/orders/{id}/pay", keyCheckout},
			{"POST", "/api/v1/orders/{id}/cancel", keyCheckout},
		},
		bodies: []string{
			"placing order {{order}} for {{user}} in {{ms}}ms",
			"asking {{callee}} about order {{order}}",
			"the order {{order}} was written in {{ms}}ms",
		},
		failures: []string{
			"order {{order}} could not be placed: {{cause}}",
		},
		upstream: []string{
			"order {{order}} did not go through: {{cause}}",
		},
		causes: []string{
			"the database refused the write",
			"the basket was empty",
			"the customer was not allowed to buy that",
		},
		exceptions: []string{
			"DatabaseWriteError",
			"EmptyBasketError",
			"NotAllowedError",
		},
		timeouts: []string{
			"order {{order}} did not go through in time",
		},
		background: []string{
			"the basket cleanup ran",
			"the abandoned baskets were swept",
			"the price list was refreshed",
		},
		ends: []behavior{
			{p: 60, key: keyCheckout, body: "order {{order}} was parked for a human to look at", status: 202, severity: "INFO", state: "held", comment: "a human has to look at the order"},
		},
		calls: []call{
			{to: "inventory-service", p: 940, key: keyCheckout, toKey: keyCheckout},
			{to: "payment-gateway", p: 940, key: keyCheckout, toKey: keyCheckout},
			{to: "order-worker", p: 940, key: keyCheckout, toKey: keyCheckout},
			{to: "notification-service", p: 900, key: keyCheckout, toKey: keyCheckout},
		},
	},
	{
		name:        "search-service",
		instance:    "77bc04de-search-service-0",
		namespace:   "shop",
		version:     "3.1.2",
		environment: "production",
		database:    "opensearch",
		thread:      "http-worker-5",
		clockSkew:   -2_100_000,
		users:       1500,
		baseMillis:  34,
		state:       "searched",
		failedState: "unsearched",
		comment:     "the index answered",
		hosts: []hostTemplate{
			{id: "i-0srch004a", name: "ip-10-0-8-51", kind: "r6i.large", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
			{id: "i-0srch004b", name: "ip-10-0-8-63", kind: "r6i.large", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
		},
		container: containerTemplate{
			id: "77bc04de", name: "search-service", image: "registry.internal/search-service",
			tags: "3.1.2", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1b",
		},
		process: processTemplate{
			executable: "search-service", commandLine: "/opt/search/bin/search-service --replicas 3",
			runtime: "java", runtimeVersion: "21.0.5",
		},
		routes: []route{
			{"GET", "/api/v1/search", keyBrowse},
			{"POST", "/api/v1/search/suggest", keyBrowse},
			{"GET", "/api/v1/search/facets", keyBrowse},
		},
		bodies: []string{
			"the query of {{user}} was answered from the index in {{ms}}ms",
			"asking the cache for {{route}}",
			"the suggestion list for {{route}} was built in {{ms}}ms",
		},
		failures: []string{
			"the query of {{user}} could not be answered: {{cause}}",
		},
		upstream: []string{
			"the query of {{user}} failed: {{cause}}",
		},
		causes: []string{
			"the index shard was cold",
			"the query was too wide",
			"the suggestion cache was empty",
		},
		exceptions: []string{
			"ShardNotReadyError",
			"QueryTooWideError",
			"SuggestionCacheEmptyError",
		},
		timeouts: []string{
			"the query of {{user}} did not come back in time",
		},
		background: []string{
			"the index segment was merged",
			"the suggestion cache was warmed",
			"the health check passed in {{ms}}ms",
		},
	},
	{
		name:        "payment-gateway",
		instance:    "c95e2a60-payment-gateway-0",
		namespace:   "shop",
		version:     "1.2.9",
		environment: "production",
		database:    "postgresql",
		thread:      "http-worker-9",
		clockSkew:   3_100_000,
		users:       800,
		baseMillis:  128,
		state:       "paid",
		failedState: "unpaid",
		comment:     "the bank answered",
		hosts: []hostTemplate{
			{id: "i-0pay006a", name: "ip-10-0-2-77", kind: "m6a.large", arch: "arm64", osName: "Ubuntu", osType: "linux", osVersion: "24.04.1"},
		},
		container: containerTemplate{
			id: "c95e2a60", name: "payment-gateway", image: "registry.internal/payment-gateway",
			tags: "1.2.9", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1a",
		},
		process: processTemplate{
			executable: "payment-gateway", commandLine: "/usr/local/bin/payment-gateway --tls",
			runtime: "rust", runtimeVersion: "1.84.0",
		},
		routes: []route{
			{"POST", "/payments/authorize", keyCheckout},
			{"POST", "/payments/capture", keyCheckout},
			{"POST", "/payments/refund", keyCheckout},
			{"GET", "/payments/{id}", keyCheckout},
		},
		bodies: []string{
			"the acquirer authorized order {{order}} for {{user}} in {{ms}}ms",
			"the acquirer answered {{status}} for order {{order}}",
			"the payment of order {{order}} was captured in {{ms}}ms",
		},
		failures: []string{
			"the acquirer refused order {{order}}: {{cause}}",
		},
		upstream: []string{
			"order {{order}} was not paid for: {{cause}}",
		},
		causes: []string{
			"the acquirer was down",
			"the card was declined",
			"the issuer needed a second try",
		},
		exceptions: []string{
			"AcquirerUnavailableError",
			"CardDeclinedError",
			"IssuerRetryError",
		},
		timeouts: []string{
			"the acquirer did not answer for order {{order}} in time",
		},
		background: []string{
			"the key store was refreshed",
			"the settlement report was written",
			"the health check passed in {{ms}}ms",
		},
	},
	{
		name:        "order-worker",
		instance:    "e5a0f342-order-worker-0",
		namespace:   "shop",
		version:     "0.9.7",
		environment: "production",
		database:    "redis",
		thread:      "worker-3",
		clockSkew:   2_300_000,
		users:       700,
		baseMillis:  18,
		state:       "fulfilled",
		failedState: "unfulfilled",
		comment:     "the worker wrote the row",
		hosts: []hostTemplate{
			{id: "i-0order003a", name: "ip-10-0-6-12", kind: "c6i.2xlarge", arch: "amd64", osName: "Debian GNU/Linux", osType: "linux", osVersion: "12.7"},
		},
		container: containerTemplate{
			id: "e5a0f342", name: "order-worker", image: "registry.internal/order-worker",
			tags: "0.9.7", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1a",
		},
		process: processTemplate{
			executable: "order-worker", commandLine: "/usr/local/bin/order-worker --queue orders --concurrency 16",
			runtime: "nodejs", runtimeVersion: "22.11.0",
		},
		routes: []route{
			{"POST", "/internal/orders/process", keyCheckout},
			{"POST", "/internal/orders/notify", keyCheckout},
			{"POST", "/internal/orders/reconcile", keyCheckout},
		},
		bodies: []string{
			"order {{order}} was written to the fulfilment queue in {{ms}}ms",
			"order {{order}} was taken off the queue",
			"the ledger row for order {{order}} was written in {{ms}}ms",
		},
		failures: []string{
			"order {{order}} could not be written: {{cause}}",
		},
		upstream: []string{
			"order {{order}} was not fulfilled: {{cause}}",
		},
		causes: []string{
			"the queue lock was not taken",
			"the ledger was full",
			"the row was written twice",
		},
		exceptions: []string{
			"QueueLockError",
			"LedgerFullError",
			"DuplicateRowError",
		},
		timeouts: []string{
			"order {{order}} was not written in time",
		},
		background: []string{
			"the queue was drained",
			"the dead letters were replayed",
			"the health check passed in {{ms}}ms",
		},
	},
	{
		name:        "inventory-service",
		instance:    "5f2c8b73-inventory-service-0",
		namespace:   "shop",
		version:     "1.0.5",
		environment: "production",
		database:    "postgresql",
		thread:      "http-worker-4",
		clockSkew:   800_000,
		users:       500,
		baseMillis:  24,
		state:       "reserved",
		failedState: "unreserved",
		comment:     "the stock was reserved",
		hosts: []hostTemplate{
			{id: "i-0inve008a", name: "ip-10-0-5-33", kind: "m6i.large", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
		},
		container: containerTemplate{
			id: "5f2c8b73", name: "inventory-service", image: "registry.internal/inventory-service",
			tags: "1.0.5", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1c",
		},
		process: processTemplate{
			executable: "inventory-service", commandLine: "/usr/local/bin/inventory-service",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"GET", "/api/v1/stock/{sku}", keyCheckout},
			{"POST", "/api/v1/stock/reserve", keyCheckout},
			{"POST", "/api/v1/stock/release", keyCheckout},
		},
		bodies: []string{
			"the stock of order {{order}} was reserved in {{ms}}ms",
			"the stock of order {{order}} was released",
		},
		failures: []string{
			"the stock of order {{order}} could not be reserved: {{cause}}",
		},
		upstream: []string{
			"the stock of order {{order}} was not reserved: {{cause}}",
		},
		causes: []string{
			"the stock ledger was unavailable",
			"the count was off by three",
			"the warehouse feed was stale",
		},
		exceptions: []string{
			"StockLedgerError",
			"CountMismatchError",
			"StaleFeedError",
		},
		timeouts: []string{
			"the stock of order {{order}} was not reserved in time",
		},
		background: []string{
			"the stock counts were reconciled",
			"the warehouse feed was read",
			"the health check passed in {{ms}}ms",
		},
	},
	{
		name:        "notification-service",
		instance:    "3b8d1f45-notification-service-0",
		namespace:   "shop",
		version:     "0.6.3",
		environment: "staging",
		database:    "postgresql",
		thread:      "worker-1",
		clockSkew:   -3_400_000,
		users:       600,
		baseMillis:  21,
		state:       "notified",
		failedState: "unnotified",
		comment:     "the customer was told",
		hosts: []hostTemplate{
			{id: "i-0noti007a", name: "ip-10-0-7-90", kind: "t3.small", arch: "amd64", osName: "Ubuntu", osType: "linux", osVersion: "22.04.4"},
		},
		container: containerTemplate{
			id: "3b8d1f45", name: "notification-service", image: "registry.internal/notification-service",
			tags: "0.6.3", runtime: "containerd",
		},
		cloud: cloudTemplate{
			provider: "aws", account: "482019374561", region: "eu-west-1", zone: "eu-west-1b",
		},
		process: processTemplate{
			executable: "notification-service", commandLine: "/usr/local/bin/notification-service --channel email,sms",
			runtime: "go", runtimeVersion: "1.24.3",
		},
		routes: []route{
			{"POST", "/internal/notify/email", keyCheckout},
			{"POST", "/internal/notify/sms", keyCheckout},
			{"POST", "/internal/notify/push", keyCheckout},
		},
		bodies: []string{
			"the message about order {{order}} went to {{user}} in {{ms}}ms",
			"the template for {{user}} was rendered in {{ms}}ms",
		},
		failures: []string{
			"the message to {{user}} did not go out: {{cause}}",
		},
		upstream: []string{
			"the message about order {{order}} did not go out: {{cause}}",
		},
		causes: []string{
			"the provider's rate limit was reached",
			"the address was wrong",
			"the template was missing",
		},
		exceptions: []string{
			"ProviderRateLimitError",
			"BadAddressError",
			"TemplateMissingError",
		},
		timeouts: []string{
			"the message to {{user}} did not go out in time",
		},
		background: []string{
			"the bounce list was swept",
			"the templates were reloaded",
			"the health check passed in {{ms}}ms",
		},
	},
}
