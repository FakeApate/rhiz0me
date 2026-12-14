// Package contract holds the single source of truth for the Factory->Operation seam
// version. The Factory advertises this version on every ProvisioningRecord it serves and
// the Monitor rejects any record whose major it does not understand (fail closed). Both
// services live in this module and reference Version here, so a bump moves them together;
// runtime skew protection still holds because an older Monitor binary carries the older
// Version baked in.
package contract

// Version is the seam contract major. It is an untyped constant so it satisfies both the
// proto's int32 field (the Factory) and the int comparison the Monitor's roster makes.
const Version = 2
