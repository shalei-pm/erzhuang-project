import type { UserSortInput } from "./user-sort";

export type OperatorCandidate = UserSortInput & { id: number };

export type AuditActorInput = {
  userId?: number | null;
  actorDisplayName?: string;
  userEmail?: string;
};

export type OperatorNameCandidate = {
  key: string;
  displayName: string;
  email: string;
};

export function actorKey(actor: AuditActorInput): string {
  const email = (actor.userEmail || "").trim().toLowerCase();
  if (email) return `email:${email}`;
  const name = (actor.actorDisplayName || "").trim();
  return name ? `name:${name}` : "";
}

// Historical audit rows may lack user_id; keep those operators searchable by name/email.
// A matching display name alone is not proof that a managed ID covers the row.
export function buildOperatorNameCandidates(actors: AuditActorInput[], users: (UserSortInput & { id: number })[]): OperatorNameCandidate[] {
  const userIds = new Set(users.map((user) => user.id));
  const userEmails = new Set(users.map((user) => (user.email || "").trim().toLowerCase()).filter(Boolean));
  const byKey = new Map<string, OperatorNameCandidate>();
  for (const actor of actors) {
    if (actor.userId != null && userIds.has(actor.userId)) continue;
    const email = (actor.userEmail || "").trim().toLowerCase();
    const name = (actor.actorDisplayName || "").trim();
    if (email && userEmails.has(email)) continue;
    const key = actorKey(actor);
    if (!key || byKey.has(key)) continue;
    byKey.set(key, { key, displayName: name, email: (actor.userEmail || "").trim() });
  }
  return [...byKey.values()];
}

export function buildOperatorOptions(users: OperatorCandidate[], actors: AuditActorInput[]): OperatorCandidate[] {
  const byId = new Map<number, OperatorCandidate>();
  for (const user of users) byId.set(user.id, user);
  for (const actor of actors) {
    if (actor.userId == null || byId.has(actor.userId)) continue;
    byId.set(actor.userId, {
      id: actor.userId,
      displayName: actor.actorDisplayName || "",
      username: "",
      email: actor.userEmail || "",
    });
  }
  return [...byId.values()];
}
