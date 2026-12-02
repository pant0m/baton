import { mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync, existsSync } from "node:fs";
import { join } from "node:path";
import { isTransactionOrigin } from "@hocuspocus/server";
import * as Y from "yjs";
import { markdown, patch, recover } from "./body";
import type { Actor, Ticket } from "./ticket";
import { reject } from "./ticket";

export type Snapshot = {content:string;revision:number;state:string|null;state_revision:number;epoch:string};
type Change = {actor:Actor};
type Journal = {base:string;revision:number;state:string;writers:Record<number,Actor>;contributors:Actor[];ticket:Ticket};
const directory = process.env.BATON_COLLAB_STATE_DIR || ".baton-collab";
export async function internal(ticket:Ticket, action:string, body?:unknown) {
  const response=await fetch(new URL("/internal/docs/"+ticket.doc+"/"+action,process.env.BATON_COLLAB_INTERNAL_URL),{
    method:"POST",headers:{"Content-Type":"application/json","X-Collab-Secret":process.env.BATON_COLLAB_SECRET!,
      "X-Workspace-ID":ticket.workspace,"X-Member-ID":ticket.id},
    body:body===undefined?undefined:JSON.stringify(body),signal:AbortSignal.timeout(4500)
  });
  if (response.status===403||response.status===404) reject("rejected");
  if (!response.ok && response.status!==409) throw new Error("internal "+action+" failed: "+response.status);
  return response;
}

export class Live {
  get workspace(){return this.ticket.workspace}
  get id(){return this.ticket.doc}
  private readonly fragment;
  private readonly path;
  private revision:number;
  private base:string;
  private writers = new Map<Y.XmlElement|Y.XmlText|Y.XmlHook,Change>();
  private contributors = new Map<string,Change>();
  private sequence:Promise<void>=Promise.resolve();
  private needsSnapshot:boolean;
  private version=0;

  constructor(readonly doc:Y.Doc, private ticket:Ticket, snapshot:Snapshot) {
    this.fragment=doc.getXmlFragment("body");
    this.path=join(directory,ticket.workspace+"_"+ticket.doc+"_"+ticket.epoch+".json");
    this.revision=snapshot.revision;
    this.base=snapshot.content;
    this.needsSnapshot=snapshot.state_revision!==snapshot.revision;
    mkdirSync(directory,{recursive:true,mode:0o700});
    if(existsSync(this.path)){
      const log:Journal=JSON.parse(readFileSync(this.path,"utf8"));
      Y.applyUpdate(doc,Buffer.from(log.state,"base64"));
      this.ticket=log.ticket;
      for(const actor of log.contributors)this.contributors.set(actor.id,{actor});
      for(const [key,actor] of Object.entries(log.writers)){
        const node=this.fragment.get(Number(key));if(node)this.writers.set(node,{actor});
      }
      patch(doc,recover(log.base,snapshot.content,markdown(doc)));
      this.needsSnapshot=true;
    } else if(snapshot.state){
      Y.applyUpdate(doc,Buffer.from(snapshot.state,"base64"));
      if(this.needsSnapshot)patch(doc,snapshot.content);
    } else patch(doc,snapshot.content);
    this.fragment.observeDeep((events,tr)=>{
      if(!isTransactionOrigin(tr.origin)||tr.origin.source!=="connection")return;
      const t:Ticket=tr.origin.connection.context.ticket;
      const change={actor:{id:t.id,type:t.type}};
      this.ticket=t;
      this.contributors.set(t.id,change);
      this.version++;
      for(const event of events){
        if(event.target===this.fragment){
          for(const item of event.changes.added)for(const node of item.content.getContent()){
            if(node instanceof Y.XmlElement || node instanceof Y.XmlText)this.writers.set(node,change);
          }
        } else {
          const index=event.path[0];
          if(typeof index==="number")this.writers.set(this.fragment.get(index),change);
        }
      }
      this.checkpoint();
    });
  }
  private image():Journal {
    const writers:Record<number,Actor>={};
    this.fragment.toArray().forEach((node,i)=>{
      const change=this.writers.get(node);if(change)writers[i]=change.actor;
    });
    return {base:this.base,revision:this.revision,ticket:this.ticket,writers,
      contributors:[...this.contributors.values()].map(c=>c.actor),state:Buffer.from(Y.encodeStateAsUpdate(this.doc)).toString("base64")};
  }
  private checkpoint(){
    writeFileSync(this.path+".new",JSON.stringify(this.image()),{mode:0o600});
    renameSync(this.path+".new",this.path);
  }
  private async reconcile(){
    const snapshot:Snapshot=await (await internal(this.ticket,"load")).json();
    if(snapshot.epoch!==this.ticket.epoch)reject("stale_epoch",4409);
    if(snapshot.revision===this.revision)return;
    const content=recover(this.base,snapshot.content,markdown(this.doc));
    patch(this.doc,content);
    this.base=snapshot.content;
    this.revision=snapshot.revision;
    this.needsSnapshot=true;
    this.checkpoint();
  }
  flush(refresh=false):Promise<void>{
    const run=this.sequence.then(async()=>{
      if(refresh)await this.reconcile();
      while(this.contributors.size || this.needsSnapshot){
        const content=markdown(this.doc);
        const changed=this.version;
        const contributors=new Map(this.contributors), writers=new Map(this.writers);
        const image=this.image();
        const response=await internal(this.ticket,"save",{epoch:this.ticket.epoch,revision:this.revision,
          content,state:image.state,contributors:image.contributors,writers:content===""?{}:image.writers});
        if(response.status===409){
          const result=await response.json();
          if(result.error?.code==="stale_epoch")reject("stale_epoch",4409);
          await this.reconcile();
          continue;
        }
        this.revision=(await response.json()).revision;
        this.base=content;
        this.needsSnapshot=false;
        for(const [key,v] of contributors)if(this.contributors.get(key)===v)this.contributors.delete(key);
        for(const [key,v] of writers)if(this.writers.get(key)===v)this.writers.delete(key);
        if(changed!==this.version)this.checkpoint();
        else if(existsSync(this.path))unlinkSync(this.path);
      }
    });
    this.sequence=run.catch(()=>{});
    return run;
  }
}
