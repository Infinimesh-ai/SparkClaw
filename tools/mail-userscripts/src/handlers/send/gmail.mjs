// Gmail send: App-CLI's DOM-managed draft (Gmail's send request carries a
// one-time token the page generates, so no native request is maintained).
// `sent` needs App-CLI's sentDOM evidence: the composer is gone and a new
// native "Message sent" notice appeared after the click. There is no Sent
// proof here: the Reader's sent match is only a candidate (Gateway checks the
// decoded headers), so an unconfirmed send stays unknown.
import {MailError} from '../common.mjs';
import {armSentNotices, createSession, discardDraft, markAttempted, prepareDraft, verifyDraft, waitSent} from './dom.mjs';
import {prepareAttachmentUpload, uploadAttachments, verifyAttachments} from './attachments.mjs';
import {click, visible, waitFor, win} from './page.mjs';

// Opens the reply target in Gmail's own route (hash navigation keeps this
// document) and waits for the exact source message to be shown.
async function openReplyTarget(request) {
  const target = request.reply_target;
  if (!/^[a-f0-9]{1,32}$/u.test(target.provider_message_id)) throw new MailError('email_reply_target_unverified');
  const source = () => [...win().document.querySelectorAll('.adn[data-legacy-message-id]')]
    .find(node => node.getAttribute('data-legacy-message-id') === target.provider_message_id && visible(node));
  if (!source()) {
    const route = `#${target.folder === 'inbox' ? 'inbox' : 'all'}/${target.provider_message_id}`;
    win().location.hash = route;
  }
  if (!await waitFor(source, 15000)) throw new MailError('email_reply_target_unverified');
}

export async function gmailSend(request, ctx) {
  const session = createSession('gmail');
  if (request.mode !== 'compose') await openReplyTarget(request);
  let notices;
  try {
    await prepareDraft(session, request);
    prepareAttachmentUpload(session.state, ctx.files);
    await uploadAttachments(session.state, ctx.files);
    await verifyDraft(session, request);
    await verifyAttachments(session.state, ctx.files);
    await ctx.submit();
  } catch (error) {
    await discardDraft(session);
    throw error;
  }
  markAttempted(session);
  notices = armSentNotices(session);
  click(session.state.send);
  return await waitSent(notices) ? ctx.sent({}) : ctx.unknown('sent_unconfirmed');
}

// Reconcile is read-only; without a page proof bound to this send, unknown.
export async function gmailReconcile() {
  return null;
}
