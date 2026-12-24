"""Join the list of run/validators with a class and a reason for every entry.

Usage: run/classify.py <list>

The classes are a reading of the two modules' sources, made by hand; the script only makes sure
that every entry has one and that no rule matches nothing. The first rule that matches an entry
wins. A difference outside the listed functions, such as a new field in a protobuf message that a
selector expression reads, is not in the list: see the wide-selector inputs.
"""

import collections
import pathlib
import re
import sys

# Which v1.14 input the two libraries judge differently.
REFUSED = "refused"  # v1.15.0 refuses what v1.14.9 accepts
ACCEPTED = "accepted"  # v1.15.0 accepts what v1.14.9 refuses
NEW = "new"  # reached only through a kind, key or value that v1.14 does not have
SAME = "same"  # no difference in what is accepted at composition

RULES = [
    (REFUSED, r"block\.conflictingVolumeKinds|VolumeConfigV1Alpha1\)\.ConflictsWithKinds", "tight-volume-name-twice"),
    (
        REFUSED,
        r"extensions\.\(ServiceConfigV1Alpha1\)\.Validate|extensions\.validateMountPath|services\.IsValidName",
        "tight-service-name, tight-service-mount-relative, tight-service-mount-nested",
    ),
    (REFUSED, r"KubeAuthorizerConfigV1Alpha1\)\.(Validate|validateWebhook)$", "tight-authorizer-*"),
    (REFUSED, r"k8s\.deniedArgPrefixes", "tight-apiserver-token-webhook-arg"),
    (REFUSED, r"network\.validateBGPNeighborBehavior|BGPInstanceConfigV1Alpha1\)\.Validate", "tight-bgp-holdtime"),
    (
        REFUSED,
        (
            r"ContainerDependsOn\)\.(Validate|Containers)$|ContainerConfigV1Alpha1\)\.(Validate|DependsOn"
            r"|dependsOnConfig)$|container\.buildContainerDependencyGraph"
        ),
        "tight-container-depends-twice",
    ),
    (
        REFUSED,
        r"container\.validateContainerVolumeMounts|Container\)\.validateContainer$",
        "tight-container-volume-undeclared, tight-container-volume-readonly",
    ),
    (
        REFUSED,
        r"config\.ResolveBackingVolume|ContainerMount\)\.(Volume|volumeMount)$",
        "brings the v1.14 userVolume key under the read-only rule: tight-container-volume-readonly",
    ),
    (REFUSED, r"extensions\.ConfigFileName", "rejects a relative mount path: tight-service-mount-relative"),
    (
        REFUSED,
        (
            r"kubelet\.(ValidateWorkloadRootMemoryReservations|effective\w+|normalizeFlag|stringMap\w+|stringSlice"
            r"|isMemoryOwnedRoot)$|Container\)\.(validateWorkloadResourceKubelet|kubeletEligible)$"
        ),
        "tight-kubelet-reserved-root (not checked in container mode)",
    ),
    (REFUSED, r"PercentageSize\)\.UnmarshalText", "moved to types/meta with a range check: tight-volume-percentage-nan"),
    (
        REFUSED,
        r"constants\.DefaultKubernetesVersion",
        "1.38.0: with no kubelet image set, Bronzeward's window check refuses",
    ),
    (ACCEPTED, r"UserVolumeConfigV1Alpha1\)\.(Validate|validateTmpfs\w*|Mount)$", "wide-tmpfs"),
    (ACCEPTED, r"ProvisioningSpec\)\.Validate", "wide-grow"),
    (ACCEPTED, r"ExternalVolumeConfigV1Alpha1\)\.Validate", "wide-external-nfs"),
    (ACCEPTED, r"celenv\.VolumeLocator", "wide-selector-system-disk, wide-selector-boot-disk"),
    (ACCEPTED, r"ContainerRunAs\)\.Validate", "user and group IDs become unsigned: wide-container-uid"),
    (ACCEPTED, r"role\.All$", "two content-library roles more for allowedRoles: wide-allowed-role"),
    (NEW, r"validate(Webhook|Denied)\w*Kubeconfig\w*|k8s\.validateDeniedKubeconfigFields", "authorizer kubeconfig"),
    (NEW, r"CredentialProvider", "credential provider configFiles"),
    (NEW, r"validateScope", "address scope"),
    (NEW, r"BondConfigV1Alpha1\)\.(Validate|Primary|usesPrimary|validatePrimary)$", "bond primary"),
    (NEW, r"EthernetConfigV1Alpha1\)\.Validate", "Ethernet flowControl"),
    (NEW, r"KubeSpanConfigV1Alpha1\)\.Validate", "KubeSpan peer endpoint filters"),
    (NEW, r"ResolverConfigV1Alpha1\)\.(Validate|LogLevel)|HostDNSConfig\)\.LogLevel", "host DNS logLevel"),
    (NEW, r"KmsgLogV1Alpha1\)\.Validate|isReservedKmsgLogField", "kernel log extraTags"),
    (NEW, r"KubeFlannelCNIConfigV1Alpha1\)\.Validate", "flannel healthzPort"),
    (NEW, r"TrimConfig\w*\)\.Validate|validateTrimSizes", "trim chunk and minimum sizes"),
    (NEW, r"bgpAuthPasswordWarnings", "BGP password, a warning"),
    (NEW, r"conflictingLinkKinds", "MacVLAN and VXLAN links"),
    (
        NEW,
        (
            r"ContainerSecurity\)|ContainerMount\)\.|ContainerConfigV1Alpha1\)\.(Devices|Restart|ValidateDevices)$"
            r"|ContainerDependsOn\)\.Network|ValidateDeviceDestination|isUnder|pathsOverlap|validateHTTPPath"
        ),
        "new container keys",
    ),
    (NEW, r"UserMountSpec\)\.Mode|block\.isOctalLiteral", "volume mount mode"),
    (NEW, r"InlineDataVolume|inlineDataVolume|isCleanRelativePath", "inline data volume"),
    (NEW, r"Seccomp(?!Profiles$)", "seccomp profile document"),
    (NEW, r"SeccompProfiles$(?<!v1alpha1\.\(Config\)\.SeccompProfiles)", "seccomp profile document"),
    (
        NEW,
        (
            r"WorkloadResource|workloadResource|workloadMemory|DefaultMemoryReserved|ResolveMemoryReserved"
            r"|ValidateWorkloadRoot(Configuration|Reservations)$|ValidateMemoryLimitConfiguration|isTalosOwnedRoot"
            r"|kernel\.|validateMemoryLimit"
        ),
        "needs a WorkloadResourceConfig document",
    ),
    (
        NEW,
        r"CPUPartition|CPUScaling|CPUReservation|cpuset|canonicalCPUList|parseRequiredCPUList|validateCPUReservationArgs",
        "needs a CPU partition or scaling document",
    ),
    (
        NEW,
        r"hypervisor|VirtualMachine|virtualMachine|ContentLibrar|StoragePool|storagehelpers",
        "virtual machine, content library and storage pool documents",
    ),
    (NEW, r"types/etcd|config/types/etcd\.", "etcd documents"),
    (NEW, r"validateStaticEndpointHostname|DiskSMARTConfigV1Alpha1", "a new document kind"),
    (NEW, r"Container\)\.(EtcdCAConfig|InlineDataVolumeConfigs)$", "accessor of a new document"),
    (NEW, r"validateContainerRawVolumeDevices", "container devices"),
    (NEW, r"CommonLinkConfig\)\.Validate$", "address scope, and warnings"),
    (NEW, r"ContainerResources\)\.Validate$", "resources.limits.swap"),
    (NEW, r"UserMountSpec\)\.Validate$", "mount owner, group and mode"),
    (SAME, r"Container\)\.(runtimeValidate\w*|validateRouteKeys)$", "node runtime check or warning"),
    (SAME, r"BlackholeRouteConfigV1Alpha1\)\.Validate|v1alpha1\.\(Config\)\.Validate", "adds warnings only"),
    (SAME, r"ClusterConfig\)\.Etcd|v1alpha1\.\(Config\)\.(EtcdCAConfig|SeccompProfiles)", "v1alpha1 accessor"),
    (SAME, r"block\.\((ByteSize|PercentageSize|Size)\)\.", "moved to types/meta, same parsing"),
    (SAME, r"meta\.|ContainerResources\)|parseMillicores|UserVolumeMount\)", "moved code, same result"),
    (SAME, r"UserMountSpec\)\.IsZero|validateVolumeName|isInvalidVolumeNameRune|maxUserVolumeNameLength",
     "same check, moved or renamed"),
    (SAME, r"\.New\w+(V1Alpha1)?$|\._$", "constructor or interface assertion"),
    (SAME, r"VersionContract\)|generate|bundle\.|secrets\.|config/generate", "generation, not validation"),
    (SAME, r"cel\.|blockhelpers|decoder\.|extensions/services", "expression evaluation, decoding or unchanged logic"),
    (
        SAME,
        r"client\.|compatibility\.|resources/|role\.|fileutils|DefaultCoreDNSVersion|ArgValue",
        "runtime, client or constant",
    ),
]


def main():
    used = collections.Counter()
    counts = collections.Counter()
    out, unmatched = [], []
    for line in pathlib.Path(sys.argv[1]).read_text().splitlines():
        if not line or line.startswith("counts "):
            continue
        for index, (verdict, pattern, reason) in enumerate(RULES):
            if re.search(pattern, line):
                used[index] += 1
                counts[verdict] += 1
                out.append(f"{verdict:8} {line} | {reason}")
                break
        else:
            unmatched.append(line)
    print(f"entries={len(out) + len(unmatched)} " + " ".join(f"{k}={counts[k]}" for k in (REFUSED, ACCEPTED, NEW, SAME)))
    for line in sorted(out):
        print(line)
    for line in unmatched:
        print(f"UNCLASSIFIED {line}")
    for index, (verdict, pattern, _) in enumerate(RULES):
        if not used[index]:
            print(f"UNUSED RULE {verdict} {pattern}")
    return 1 if unmatched else 0


if __name__ == "__main__":
    sys.exit(main())
