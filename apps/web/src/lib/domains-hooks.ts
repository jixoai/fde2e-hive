// FDE2E Hive web —— 域名管理 TanStack Query hooks（写操作成功后失效 ["domains"]）。
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  domainsApi,
  type DnsDomainQuery,
  type DnsRecordInput,
  type DnsRecordQuery,
  type DomainChannel,
  type DomainChannelInput,
  type DomainChannelPatch,
} from "@/lib/domains-api";

export const domainsQueryKeys = {
  all: ["domains"] as const,
  ramAccounts: ["domains", "ram-accounts"] as const,
  channels: ["domains", "channels"] as const,
  domains: (query: DnsDomainQuery) => ["domains", "list", query] as const,
  records: (domainName: string, query: DnsRecordQuery) =>
    ["domains", "records", domainName, query] as const,
};

function useInvalidateDomains() {
  const queryClient = useQueryClient();
  return () => void queryClient.invalidateQueries({ queryKey: domainsQueryKeys.all });
}

export function useDomainsRamAccounts(enabled = true) {
  return useQuery({
    queryKey: domainsQueryKeys.ramAccounts,
    queryFn: () => domainsApi.ramAccounts(),
    enabled,
  });
}

export function useDomainsChannels(enabled = true) {
  return useQuery({
    queryKey: domainsQueryKeys.channels,
    queryFn: () => domainsApi.channels(),
    enabled,
  });
}

export function useCreateDomainChannel() {
  const invalidate = useInvalidateDomains();
  return useMutation({
    mutationFn: (input: DomainChannelInput) => domainsApi.createChannel(input),
    onSuccess: invalidate,
  });
}

export function useUpdateDomainChannel() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: DomainChannelPatch }) =>
      domainsApi.updateChannel(id, input),
    onSuccess: (data) => {
      // Write the updated channel into the channels cache. The broad ["domains"]
      // invalidation would refetch the records query synchronously while the
      // page has not re-rendered yet (still seeing the old enabled status); a
      // channel edit does not change remote DNS records anyway, so only the
      // channel list is refreshed.
      queryClient.setQueryData<{ items: DomainChannel[] }>(
        domainsQueryKeys.channels,
        (previous) =>
          previous
            ? {
                items: previous.items.map((channel) =>
                  channel.id === data.channel.id ? data.channel : channel,
                ),
              }
            : previous,
      );
      void queryClient.invalidateQueries({ queryKey: domainsQueryKeys.channels });
    },
  });
}

export function useDeleteDomainChannel() {
  const invalidate = useInvalidateDomains();
  return useMutation({
    mutationFn: (id: string) => domainsApi.deleteChannel(id),
    onSuccess: invalidate,
  });
}

export function useTestDomainChannel() {
  const invalidate = useInvalidateDomains();
  return useMutation({
    mutationFn: (id: string) => domainsApi.testChannel(id),
    onSettled: invalidate,
  });
}

export function useDnsDomains(query: DnsDomainQuery, enabled = true) {
  return useQuery({
    queryKey: domainsQueryKeys.domains(query),
    queryFn: () => domainsApi.domains(query),
    enabled,
  });
}

export function useDnsRecords(domainName: string | null, query: DnsRecordQuery, enabled = true) {
  return useQuery({
    queryKey: domainsQueryKeys.records(domainName ?? "", query),
    queryFn: () => domainsApi.records(domainName ?? "", query),
    enabled: Boolean(domainName) && enabled,
  });
}

export function useCreateDnsRecord() {
  const invalidate = useInvalidateDomains();
  return useMutation({
    mutationFn: ({ domainName, input }: { domainName: string; input: DnsRecordInput }) =>
      domainsApi.createRecord(domainName, input),
    onSuccess: invalidate,
  });
}

export function useUpdateDnsRecord() {
  const invalidate = useInvalidateDomains();
  return useMutation({
    mutationFn: ({ recordId, input }: { recordId: string; input: DnsRecordInput }) =>
      domainsApi.updateRecord(recordId, input),
    onSuccess: invalidate,
  });
}

export function useDeleteDnsRecord() {
  const invalidate = useInvalidateDomains();
  return useMutation({
    mutationFn: ({ recordId, channelId }: { recordId: string; channelId?: string }) =>
      domainsApi.deleteRecord(recordId, channelId),
    onSuccess: invalidate,
  });
}
