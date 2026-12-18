// Package outbound provides shared infrastructure used by both outbound webhooks
// and Edge -> Central synchronization, including allowed_hosts policy enforcement,
// idle-timeout streaming HTTP clients, FilterGroup validation and in-memory
// evaluation, entry lifecycle listeners, exponential backoff, and Edge hardware
// instance ID resolution.
package outbound
