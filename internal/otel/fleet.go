package otel

import (
	"fmt"
	"hash/fnv"
	"time"
)

// The fleet: **the pods a service runs**, over the window.
//
// **A real fleet churns** ⇒ ⇒ — a deployment rolls and the pods are
// replaced, the replica count goes up and down with the load, and a pod
// lands on one node and stays there until it is replaced ⇒ ⇒ ⇒ — because a
// dataset where every record says the same pod name is a dataset of one
// machine pretending to be many ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The pods are named by their hash** ⇒ ⇒ — so the name says which
// roll the pod belongs to, and the instance id says which pod it is ⇒ ⇒ ⇒.
type fleet struct {
	// The generations of every service, in the order they come and go.
	generations []generation
	// The names of the services, in the order of the catalogue.
	order []string
}

// A generation — **one roll of the pods** of a service.
type generation struct {
	// The service it belongs to.
	service string
	// When it started.
	from int64
	// When it ended.
	to int64
	// The pods of the roll.
	pods []pod
}

// A pod — **one replica of a service**, for a while.
type pod struct {
	// The name of the pod — `k8s.pod.name`.
	name string
	// The uid of the pod — `k8s.pod.uid`.
	//
	// ⇒ ⇒ **The uid is the pod's own** ⇒ ⇒ — it is a different one for every
	// pod that ever ran, and it never changes while the pod lives ⇒ ⇒ ⇒ —
	// because it is what tells two pods apart when the names do not ⇒ ⇒ ⇒ ⇒.
	uid string
	// The instance — `service.instance.id`.
	instance string
	// The container it runs in — `container.id`.
	container string
	// The node it runs on — `host.*` and `k8s.node.name`.
	host hostTemplate
	// The process it runs — `process.pid`.
	pid int
}

// The roll: **how often a service replaces its pods**, in minutes.
//
// **Every few minutes** ⇒ ⇒ — a deployment does not wait for the night, and
// a fleet that never rolls is a fleet nobody ships to ⇒ ⇒ ⇒.
const rollMinutes = 10

// buildFleet: **the pods of every service**, over the window.
func buildFleet(services []serviceTemplate, start, span int64) *fleet {
	out := &fleet{}
	roll := int64(rollMinutes) * int64(time.Minute)
	// **A long window does not need a roll a minute** ⇒ ⇒ — the pod changes
	// often enough, and the window stays readable ⇒ ⇒ ⇒.
	if span/24 > roll {
		roll = span / 24
	}
	for _, service := range services {
		out.order = append(out.order, service.name)
		for from := start; from < start+span; from += roll {
			to := from + roll
			if to > start+span {
				to = start + span
			}
			// **The replica count follows the load** ⇒ ⇒ — a service that is
			// busy at the hour has more pods at the hour ⇒ ⇒ ⇒.
			replicas := 1 + int(hashOf(service.name, "replicas", fmt.Sprint(from))%3)
			pods := make([]pod, 0, replicas)
			for replica := 0; replica < replicas; replica++ {
				pods = append(pods, newPod(service, from, replica))
			}
			out.generations = append(out.generations, generation{
				service: service.name,
				from:    from,
				to:      to,
				pods:    pods,
			})
		}
	}
	return out
}

// newPod: **one pod of a service**, in one roll.
func newPod(service serviceTemplate, at int64, replica int) pod {
	seed := fmt.Sprintf("%s/%d/%d", service.name, at, replica)
	suffix := hexOfNumber(hashOf(seed, "name"))
	name := fmt.Sprintf("%s-%s-%s", service.name, suffix[:5], hexOfNumber(hashOf(seed, "rand"))[:5])
	host := service.hosts[int(hashOf(seed, "host")%uint64(len(service.hosts)))]
	return pod{
		name:      name,
		uid:       uuidOf(seed),
		instance:  fmt.Sprintf("%s-%s", service.name, suffix[:8]),
		container: hexOfNumber(hashOf(seed, "container"))[:16],
		host:      host,
		pid:       1000 + int(hashOf(seed, "pid")%60000),
	}
}

// uuidOf: **a uid in the shape a Kubernetes uid has** ⇒ ⇒ — eight, four, four,
// four and twelve hexadecimal characters ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The seed decides it** ⇒ ⇒ — so a pod keeps its uid for its whole
// life, and two pods never share one ⇒ ⇒ ⇒ ⇒.
func uuidOf(seed string) string {
	raw := hexOfNumber(hashOf(seed, "uid")) + hexOfNumber(hashOf(seed, "uid", "more"))
	return raw[0:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:32]
}

// podFor: **the pod that answers a service at a moment**.
//
// ⇒ ⇒ **The hash picks the replica** ⇒ ⇒ — so the traffic of a service is
// spread over its replicas, and the same request always lands on the same
// one ⇒ ⇒ ⇒.
func (f *fleet) podFor(service string, at int64, key string) (pod, bool) {
	for _, generation := range f.generations {
		if generation.service != service {
			continue
		}
		if at < generation.from || at >= generation.to {
			continue
		}
		pods := generation.pods
		return pods[int(hashOf(key, service)%uint64(len(pods)))], true
	}
	return pod{}, false
}

// instancesOf: **how many different instances a service has had** — the
// measure of a fleet that churns.
func (f *fleet) instancesOf(service string) map[string]bool {
	out := map[string]bool{}
	for _, generation := range f.generations {
		if generation.service != service {
			continue
		}
		for _, one := range generation.pods {
			out[one.instance] = true
		}
	}
	return out
}

// hexOfNumber: **a number in hex** — sixteen characters, always.
func hexOfNumber(number uint64) string {
	return fmt.Sprintf("%016x", number)
}

// hashOf: **a stable hash of a few things** — the same words always give the
// same number, on every machine ⇒ ⇒.
func hashOf(parts ...string) uint64 {
	hasher := fnv.New64a()
	for _, part := range parts {
		_, _ = hasher.Write([]byte(part))
		_, _ = hasher.Write([]byte{0})
	}
	return hasher.Sum64()
}
