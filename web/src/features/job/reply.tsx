import React, { useState, type ChangeEvent, type FormEvent, type KeyboardEvent } from "react";
import { LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { JobService } from "@/gen/tsune/v1/jobs_pb";
import type { JobStateName } from "@/shared/jobs";
import { useAction, useWrite } from "@/api/query";
import { isApplePlatform } from "@/components/shortcuts";
import { LinkedMessage } from "./linked-message";

// The longest note ReplyJob takes.
export const maxReplyBytes = 4096;

export const replyHints: Record<JobStateName, string> = {
  queued: "The queued run reads your reply when it starts",
  running: "Your reply waits for this run to end, and the next run reads it",
  waiting: "Your reply waits for the gate, and the run after it reads it",
  waiting_for_ci: "Replying runs the job again on its branch",
  closing: "Replying runs the job again on its branch",
  needs_you: "Replying runs the job again on its branch",
  done: "Replying runs the job again on its branch",
  failed: "Replying runs the job again on its branch",
  cancelled: "Replying runs the job again on its branch",
};

const replyId = "job-reply";
const isSubmitShortcut = (event: KeyboardEvent) => event.key === "Enter" && (event.metaKey || event.ctrlKey);
const bytesOf = (text: string) => new TextEncoder().encode(text.trim()).length;

export function ReplyBox({ jobId, state }: { jobId: string; state: JobStateName }) {
  const [message, setMessage] = useState("");
  const [sent, setSent] = useState(false);
  const replyJob = useWrite(JobService.method.replyJob);
  const { busy, error, run } = useAction();
  const pending = busy !== null;
  const tooLong = bytesOf(message) > maxReplyBytes;
  const apple = isApplePlatform();

  async function send(event: FormEvent | KeyboardEvent) {
    event.preventDefault();
    if (pending || tooLong || !message.trim()) return;
    if (!await run("reply", () => replyJob.mutateAsync({ jobId, message: message.trim() }))) return;
    setMessage("");
    setSent(true);
  }

  const hintId = `${replyId}-hint`;
  const problem = tooLong ? `A reply is at most ${maxReplyBytes} bytes` : error;
  return <form data-reply onSubmit={send} onKeyDown={event => { if (isSubmitShortcut(event)) send(event); }} noValidate aria-label="Reply" className="relative flex min-w-0 flex-col gap-2">
    <label htmlFor={replyId} className="sr-only">Reply to the next run</label>
    <Textarea
      id={replyId}
      rows={2}
      value={message}
      onChange={(event: ChangeEvent<HTMLTextAreaElement>) => { setMessage(event.target.value); setSent(false); }}
      placeholder="Tell the next run what to change"
      aria-invalid={problem ? true : undefined}
      aria-describedby={problem ? `${hintId} ${replyId}-error` : hintId}
      disabled={pending}
      className="max-h-64 min-h-16 resize-none field-sizing-content"
    />
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <p id={hintId} data-reply-hint className="min-w-0 text-sm text-pretty text-text-secondary">{replyHints[state]}</p>
      <span role="status" className="sr-only">{sent ? "Reply sent" : ""}</span>
      <Button type="submit" disabled={pending || tooLong || !message.trim()} aria-busy={pending || undefined} aria-keyshortcuts="Meta+Enter Control+Enter">
        {pending && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
        {pending ? "Sending" : "Reply"}
        {!pending && <span aria-hidden="true" className="rounded-inner border border-current/40 px-1 text-xs font-normal max-md:hidden">{apple ? "⌘↵" : "Ctrl ↵"}</span>}
      </Button>
    </div>
    {problem && <p id={`${replyId}-error`} role="alert" className="text-sm text-pretty text-(--status-stopped-fg)"><LinkedMessage text={problem} /></p>}
  </form>;
}
