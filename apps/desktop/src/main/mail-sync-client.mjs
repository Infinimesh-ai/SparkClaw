import crypto from 'node:crypto';
import { ignoreError } from "./diagnostics.mjs";

const scope = (connection) => ({deployment_id:connection.deploymentID,owner_id:connection.ownerID,client_id:connection.clientID});
const ID = /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,159}$/u;
const MAX_FILE_BYTES = 64*1024*1024;
const validPart = part => part?.available === true && /^sha256:[a-f0-9]{64}$/u.test(part.sha256) && Number.isSafeInteger(part.size) && part.size >= 0 && part.size <= MAX_FILE_BYTES;
export class MailSyncClient {
  constructor({store,localStore,getConnection,getFetch,getFileFetch,preferCurrentFiles=()=>false,installationID,ensureInstallation=async()=>{}}) {
    Object.assign(this,{store,localStore,getConnection,getFetch,getFileFetch,preferCurrentFiles,installationID,ensureInstallation});
    this.inflight=new Map();this.controllers=new Set();this.generation=0;this.active=true;
  }
  start(){this.active=true;return this;}
  close(){this.active=false;this.generation++;for(const controller of this.controllers)controller.abort();this.controllers.clear();this.inflight.clear();}
  #assertActive(generation,signal){if(!this.active||generation!==this.generation)throw new Error('Mail sync is paused; reconnect before synchronizing');signal?.throwIfAborted();}
  #connection(){const connection=this.getConnection();if(!connection) throw new Error('Mail sync is locked; sign in first');return connection;}
  read(mailbox){return this.store.read(scope(this.#connection()),mailbox);}
  catalog(){return this.store.catalog(scope(this.#connection()));}
  async saveAttachment(mailbox,mailID,partID,conversationID){
    const generation=this.generation;this.#assertActive(generation);
    if (typeof mailbox !== 'string' || !ID.test(mailbox) || typeof mailID !== 'string' || !ID.test(mailID) || typeof partID !== 'string' || partID && !ID.test(partID)) throw new Error('Mail attachment identity is invalid');
    const connection=this.#connection(); const identity=scope(connection);
    if(!this.localStore||!this.getFileFetch)throw new Error('Attachment saving is unavailable');
    this.localStore.read(identity,conversationID);
    const mail=this.store.read(identity,mailbox).messages.find((value)=>value.id===mailID);
    let part=mail?.attachments.find((value)=>value.id===partID);
    const cached = !this.preferCurrentFiles() && !!mail && partID !== '';
    let route = `/api/v1/mail/${encodeURIComponent(mailbox)}/messages/${encodeURIComponent(mailID)}/attachments/${encodeURIComponent(partID)}`;
    if (cached && !validPart(part)) throw new Error('Synchronize an available attachment within 64 MiB before saving it');
    await this.ensureInstallation();
    this.#assertActive(generation);
    if(this.getConnection()!==connection)throw new Error('Mail login changed');
    if (!cached) {
      // The full popup reads current service projections directly and must not
      // require a separate cache synchronization before downloading a file.
      const message = await this.#request(`/api/email/messages/${encodeURIComponent(mailID)}`, {}, generation);
      if (message.id !== mailID || message.mailbox_id !== mailbox) throw new Error('Mail attachment ownership differs');
      part = partID ? message.attachments?.find(value => value.id === partID) : { name: 'original.eml', available: message.original_available };
      if (!part?.available || typeof part.name !== 'string' || !part.name || part.name.length > 1024) throw new Error('The mail attachment is unavailable');
      route = `/api/email/messages/${encodeURIComponent(mailID)}/file${partID ? `?part_id=${encodeURIComponent(partID)}` : ''}`;
    }
    this.#assertActive(generation);
    if(this.getConnection()!==connection)throw new Error('Mail login changed');
    const content=await this.#file(connection,route,generation,cached?part:undefined);
    return this.localStore.saveFile(identity,conversationID,part.name,content);
  }
  // A file arrives in chunks of JSON: each names the file's size and its own
  // offset, and the offset of the next one until the last. A digest is checked
  // when the backend has one, which for an original only the first chunk does.
  async #file(connection,route,generation,manifest){
    const chunks=[];let offset=0,size=manifest?.size,digest=manifest?.sha256.slice('sha256:'.length);
    for(;;){
      if(this.getConnection()!==connection)throw new Error('Mail login changed');
      const separator=route.includes('?')?'&':'?';
      const chunk=await this.#request(offset?`${route}${separator}offset=${offset}`:route,{fetch:this.getFileFetch()},generation);
      if(!Number.isSafeInteger(chunk?.size)||chunk.size<0||typeof chunk.data!=='string'||chunk.offset!==offset)throw new Error('Mail attachment chunk is malformed');
      if(chunk.size>MAX_FILE_BYTES)throw new Error('Mail attachment exceeds the 64 MiB limit');
      size??=chunk.size;
      if(chunk.size!==size)throw new Error('Mail attachment size differs from its manifest');
      if(chunk.sha256){
        const value=/^(?:sha256:)?([a-f0-9]{64})$/u.exec(chunk.sha256)?.[1];
        if(!value||value!==(digest??=value))throw new Error('Mail attachment integrity differs from its manifest');
      }
      const bytes=Buffer.from(chunk.data,'base64');
      chunks.push(bytes);offset+=bytes.length;
      if(chunk.next_offset===undefined)break;
      if(!bytes.length||chunk.next_offset!==offset||offset>=size)throw new Error('Mail attachment chunk is out of order');
    }
    const content=Buffer.concat(chunks);
    if(content.length!==size)throw new Error('Mail attachment size differs from its manifest');
    if(digest&&crypto.createHash('sha256').update(content).digest('hex')!==digest)throw new Error('Mail attachment integrity differs from its manifest');
    return content;
  }
  async #request(path, {method='GET', body, fetch=this.getFetch()}={},generation=this.generation){
    this.#assertActive(generation);
    const connection=this.#connection();
    const controller=new AbortController();this.controllers.add(controller);
    const signal=AbortSignal.any([controller.signal,AbortSignal.timeout(30000)]);
    try {
      const response=await fetch(`${connection.origin}${path}`,{method, ...(body!==undefined?{body}:{}),headers:{Accept:'application/json','X-SparkClaw-Installation':this.installationID,...(body!==undefined?{'Content-Type':'application/json'}:{})},redirect:'manual',signal});
      this.#assertActive(generation,signal);
      if(response.status===401||response.status===403)throw new Error('Mail authorization expired; sign in again');
      if(response.status===409){const error=new Error('Mail cursor reset required');error.code='MAIL_RESET';throw error;}
      if(!response.ok)throw new Error('Mail service is unavailable; the last complete cache is retained');
      if(this.getConnection()!==connection) throw new Error('Mail login changed while synchronizing');
      const reader=response.body?.getReader();if(!reader)throw new Error('Mail response is empty');const chunks=[];let size=0;
      try {for(;;){const {done,value}=await reader.read();this.#assertActive(generation,signal);if(done)break;size+=value.byteLength;if(size>1024*1024)throw new Error('Mail response exceeds capacity');chunks.push(value);}}finally{await reader.cancel().catch(ignoreError("mail-sync-client:reader.cancel"));}
      this.#assertActive(generation,signal);
      if(this.getConnection()!==connection) throw new Error('Mail login changed while synchronizing');
      return JSON.parse(Buffer.concat(chunks).toString('utf8'));
    } finally {this.controllers.delete(controller);}
  }
  async refreshCatalog(){const generation=this.generation;this.#assertActive(generation);const connection=this.#connection();await this.ensureInstallation();this.#assertActive(generation);const result=await this.#request('/api/v1/mail/mailboxes',{},generation);this.#assertActive(generation);if(this.getConnection()!==connection)throw new Error('Mail login changed');return this.store.catalog(scope(connection),result.mailboxes);}
  sync(mailbox){
    const connection=this.#connection();const key=JSON.stringify([scope(connection),mailbox]);
    if(this.inflight.has(key))return this.inflight.get(key);
    const generation=this.generation;
    const operation=this.#sync(connection,mailbox,generation).finally(()=>{if(this.inflight.get(key)===operation)this.inflight.delete(key);});this.inflight.set(key,operation);return operation;
  }
  async #sync(connection,mailbox,generation){
    this.#assertActive(generation);await this.ensureInstallation();this.#assertActive(generation);const identity=scope(connection);let resets=0;
    // The service and disk are bounded; avoid a busy mailbox keeping one IPC
    // request alive indefinitely. The next explicit sync resumes the cursor.
    for(let pages=0;pages<250;pages++){
      this.#assertActive(generation);
      if(this.getConnection()!==connection)throw new Error('Mail login changed');
      const cursor=this.store.cursor(identity,mailbox);
      let response;
      try {response=await this.#request(`/api/v1/mail/${encodeURIComponent(mailbox)}/sync`,{method:'POST',body:JSON.stringify({cursor,limit:100})},generation);}
      catch(error){this.#assertActive(generation);if(error.code==='MAIL_RESET'&&resets++<3){this.store.reset(identity,mailbox);continue;}throw error;}
      this.#assertActive(generation);
      const cached=this.store.apply(identity,mailbox,response,cursor);if(!response.more)return cached;
    }
    throw new Error('Mail sync paused at its page limit; retry to continue');
  }
}
