import assert from "node:assert/strict";
import test from "node:test";
import { refreshAPIRules } from "./reconcile-local-api-egress.mjs";
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { mkdtempSync, writeFileSync, mkdirSync, readFileSync, rmSync, symlinkSync, existsSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { fileURLToPath } from "node:url";
import { fingerprint } from "../release/stable-inventory.mjs";

function fixture() { return { metadata: { name: "control-plane-exact-runtime-paths", namespace: "kodex-system" }, spec: {
  podSelector: { matchLabels: { "app.kubernetes.io/name": "control-plane" } }, policyTypes: ["Ingress", "Egress"],
  ingress: [{ ports: [{ port: 9090, protocol: "TCP" }] }], egress: [
    { to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "kube-system" } }, podSelector: { matchLabels: { "k8s-app": "kube-dns" } } }], ports: [{ port: 53, protocol: "UDP" }] },
    { to: [{ ipBlock: { cidr: "172.19.0.2/32" } }], ports: [{ port: 6443, protocol: "TCP" }] }] } }; }
test("only API destination changes, obsolete address disappears and stable reconciliation is idempotent", () => {
  const before = fixture(), snapshot = structuredClone(before), after = refreshAPIRules(before, ["172.19.0.4"], [6443]);
  assert.deepEqual(before, snapshot); assert.deepEqual(after.ingress, before.spec.ingress); assert.deepEqual(after.egress[0], before.spec.egress[0]);
  assert.deepEqual(after.egress[1].to, [{ ipBlock: { cidr: "172.19.0.4/32" } }]);
  assert.deepEqual(refreshAPIRules({ ...before, spec: after }, ["172.19.0.4"], [6443]), after);
});
test("unknown workload, port, selectors, except ranges and incomplete discovery fail closed", () => {
  for (const mutate of [p => p.metadata.name = "foreign", p => p.metadata.namespace = "foreign",
    p => p.spec.podSelector.matchLabels["app.kubernetes.io/name"] = "agent-runner",
    p => p.spec.egress[1].to[0].ipBlock.except = ["172.19.0.3/32"],
    p => p.spec.egress[1].to.push({ podSelector: {} }), p => p.spec.egress[1].ports.push({ port: 443, protocol: "TCP" }),
    p => p.spec.egress.push(structuredClone(p.spec.egress[1]))]) {
    const policy = fixture(); mutate(policy); assert.throws(() => refreshAPIRules(policy, ["172.19.0.4"], [6443]));
  }
  for (const [ips, ports] of [[[], [6443]], [["invalid"], [6443]], [["172.19.0.4"], [443]], [["172.19.0.4", "172.19.0.4"], [6443]]])
    assert.throws(() => refreshAPIRules(fixture(), ips, ports));
});

async function localCLI(t) {
  const home = mkdtempSync(join(tmpdir(), "api-timer-"));
  t.after(() => rmSync(home, { recursive:true, force:true }));
  const bin = join(home, "bin"), key = join(home, ".kube/config"), plan = join(home, "plan.json");
  mkdirSync(bin); mkdirSync(join(home, ".kube")); symlinkSync("/bin/cat", join(bin, "cat"));
  const connection = { "current-context":"k3d-kodex",
    contexts:[{name:"k3d-kodex",context:{cluster:"c",user:"u"}}],
    clusters:[{name:"c",cluster:{server:"https://synthetic.invalid"}}],
    users:[{name:"u",user:{token:"fixture"}}] };
  const raw = JSON.stringify(connection);
  writeFileSync(key, raw, { mode:0o600 });
  const commands = {
    kubectl: `const args = process.argv.slice(2),fs = require("node:fs"),root = process.env.HOME;
      if(args.includes("view")){
        process.stdout.write(fs.readFileSync(args[args.indexOf("--kubeconfig")+1]));
        process.exit(0);
      }
      const path=process.env.KUBECONFIG;
      fs.appendFileSync(root+"/requests",path+"\\n");
      if(path===root+"/.kube/config" || fs.readFileSync(path,"utf8")!==${JSON.stringify(raw)})process.exit(2);
      if(fs.existsSync(root+"/matrix")){
        const policies=JSON.parse(fs.readFileSync(root+"/matrix"));
        const current=policies.find(p=>args.includes(p.metadata.name));
        if(args.includes("patch")){
          if(current.metadata.name===fs.readFileSync(root+"/abort","utf8"))process.exit(4);
          const patch=JSON.parse(fs.readFileSync(0));
          require("node:assert/strict").deepEqual(patch.slice(0,3),[
            {op:"test",path:"/metadata/uid",value:current.metadata.uid},
            {op:"test",path:"/metadata/resourceVersion",value:current.metadata.resourceVersion},
            {op:"test",path:"/spec",value:current.spec}]);
          current.spec=patch[3].value;
          current.metadata.resourceVersion="2";
          fs.writeFileSync(root+"/matrix",JSON.stringify(policies));
          fs.appendFileSync(root+"/writes",current.metadata.uid+"\\n");
          console.log("patched");process.exit(0);
        }
        if(args.includes("networkpolicies")||current){
          console.log(JSON.stringify(current??{items:policies}));process.exit(0);
        }
      }
      if(fs.existsSync(root+"/swap"))fs.writeFileSync(root+"/.kube/config","replaced");
      if(args.includes("patch")){
        const patch=JSON.parse(fs.readFileSync(0));
        if(!patch.some(op=>op.op==="test"&&op.path==="/metadata/uid"&&op.value==="policy-0"))process.exit(3);
        fs.writeFileSync(root+"/changed","yes"); console.log("patched");process.exit(0);
      }
      const replace=fs.existsSync(root+"/swap")&&!fs.existsSync(root+"/changed");
      const data = args.includes("networkpolicies") ? {items:["control-plane","runtime-controller","secret-broker","session-archive","image-admission-controller"].map((n,i) => ({
        metadata:{namespace:"kodex-system",uid:"policy-"+i,resourceVersion:"1",name:["control-plane-exact-runtime-paths","runtime-controller-exact-paths","secret-broker-exact-runtime-paths","session-archive-exact-paths","kodex-image-admission-controller-exact-paths"][i]},
        spec:{podSelector:{matchLabels:{"app.kubernetes.io/name":n}},egress:[{ports:[{port:6443,protocol:"TCP"}],to:[{ipBlock:{cidr:replace&&!i?"192.0.2.2/32":"192.0.2.1/32"}}]}]}}))} :
        args.includes("endpointslices") ? {items:[{addressType:"IPv4", endpoints:[{conditions:{ready:true},addresses:["192.0.2.1"]}],ports:[{port:6443}]}]} :
        args.includes("nodes") ? {items:[{status:{conditions:[{type:"Ready",status:"True"}],addresses:[{type:"InternalIP",address:"192.0.2.1"}]}}]} :
        args.includes("networkpolicy")?{metadata:{uid:"policy-0"},spec:{podSelector:{matchLabels:{"app.kubernetes.io/name":"control-plane"}},
          egress:[{ports:[{port:6443,protocol:"TCP"}],to:[{ipBlock:{cidr:"192.0.2.1/32"}}]}]}}:
        {metadata:{uid:args.includes("kube-system")?"cluster":"namespace"}};
      console.log(JSON.stringify(data));`,
    loginctl: 'console.log("yes")',
    systemctl: `const args = process.argv.slice(2);
      if(args.includes("show")){
        const properties = {FragmentPath:process.env.HOME+"/.config/systemd/user/"+args[2],DropInPaths:"",NeedDaemonReload:"no",
          ActiveState:"active",UnitFileState:"enabled",Result:"success",ExecMainExitTimestampMonotonic:"123"};
        console.log(properties[args[3].split("=")[1]]);
      } else require("node:fs").appendFileSync(process.env.HOME+"/effects",args.join(" ")+"\\n");`,
  };
  for (const [name, body] of Object.entries(commands))
    writeFileSync(join(bin,name), "#!" + process.execPath + "\n" + body, {mode:0o700});
  const script = fileURLToPath(new URL("./reconcile-local-api-egress.mjs", import.meta.url));
  const call = (env,...args) => JSON.parse(execFileSync(process.execPath,[script,...args],
    {env:{HOME:home,PATH:bin,...env},timeout:15000,stdio:"pipe"}));
  const run = (...args) => call({KUBECONFIG:key},...args);
  const sealed = join(home,"snapshot");
  writeFileSync(sealed,raw,{mode:0o600});
  const wizard = (...args) => call({KUBECONFIG:sealed,
    KODEX_PORTABLE_CONNECTION_SHA256:createHash("sha256").update(raw).digest("hex")},...args);
  return { home, key, raw, plan, run, wizard, sealed, connection };
}

test("таймер хранит постоянный kubeconfig и проверяет активную службу без повторной установки", async t => {
  const { home, key, raw, plan, run, wizard, sealed, connection } = await localCLI(t);
  const reviewed = run("plan","--output",plan);
  const options = ["--plan",plan,"--approved-plan-sha",reviewed.planSHA256];
  assert.throws(() => run("install-timer",...options,"--reviewed-endpoints-sha256","0".repeat(64)));
  const endpoints = fingerprint({endpointIPs:reviewed.endpointIPs,endpointPorts:reviewed.endpointPorts});
  const calls = join(home,"requests");
  writeFileSync(calls,"");
  writeFileSync(join(home,"swap"),"");
  assert.throws(() => wizard("install-timer",...options,"--reviewed-endpoints-sha256",endpoints));
  assert.ok(!existsSync(join(home,"effects")));
  assert.deepEqual(readFileSync(calls,"utf8").trim().split("\n"),Array(5).fill(sealed));
  rmSync(join(home,"swap"));
  writeFileSync(key,raw);
  assert.equal(wizard("install-timer",...options,"--reviewed-endpoints-sha256",endpoints).phase,"OPERATOR_TIMER_INSTALLED");
  const unit = join(home,".config/systemd/user/kodex-api-egress-reconcile.service");
  assert.ok(readFileSync(unit,"utf8").includes("KUBECONFIG="+key+"\n"));
  const events = readFileSync(join(home,"effects"),"utf8");
  assert.equal(wizard("timer-readback",...options).phase,"OPERATOR_TIMER_VERIFIED");
  // Изменяем исходный путь после первого GET. PATCH и повторное чтение
  // должны использовать тот же снимок. Новый запуск заново проверяет исходник.
  writeFileSync(calls,"");
  writeFileSync(join(home,"swap"),"");
  assert.equal(run("reconcile",...options).changed,1);
  assert.equal(readFileSync(key,"utf8"),"replaced");
  const observed = readFileSync(calls,"utf8").trim().split("\n");
  assert.equal(observed.length,7);
  assert.equal(new Set(observed).size,1);
  assert.ok(!existsSync(observed[0]));
  for(const user of [{exec:{command:"other"}},{tokenFile:"other"}]){
    writeFileSync(key,JSON.stringify({...connection,users:[{name:"u",user}]}));
    assert.throws(() => run("reconcile",...options));
  }
  assert.equal(readFileSync(calls,"utf8").trim().split("\n").length,7);
  writeFileSync(key,raw);
  writeFileSync(unit,"replaced");
  assert.throws(() => run("timer-readback",...options));
  assert.equal(readFileSync(join(home,"effects"),"utf8"),events);
});

test("после обрыва ручной сверки продолжение меняет только остаток по подтверждённым версиям", async t => {
  const { home, plan, run } = await localCLI(t);
  const matrix = join(home, "matrix"), abort = join(home, "abort"), writes = join(home, "writes");
  const names = ["control-plane-exact-runtime-paths", "kodex-image-admission-controller-exact-paths",
    "runtime-controller-exact-paths", "secret-broker-exact-runtime-paths", "session-archive-exact-paths"];
  const policies = names.map((name, i) => {
    const policy = fixture();
    Object.assign(policy.metadata, { name, uid: "u" + i, resourceVersion: "1" });
    policy.spec.podSelector.matchLabels["app.kubernetes.io/name"] =
      ["control-plane", "image-admission-controller", "runtime-controller", "secret-broker", "session-archive"][i];
    if (i > 1) policy.spec.egress[1].to[0].ipBlock.cidr = "192.0.2.1/32";
    return policy;
  });
  writeFileSync(matrix, JSON.stringify(policies.reverse()));
  writeFileSync(abort, names[1]);
  const approval = run("plan", "--output", plan);
  const options = ["--plan", plan, "--approved-plan-sha", approval.planSHA256,
    "--reviewed-endpoints-sha256", fingerprint({endpointIPs:approval.endpointIPs,endpointPorts:approval.endpointPorts})];
  const apply = report => run("reconcile", ...options, "--reviewed-policies-sha256", fingerprint(report.policyPins));
  assert.throws(() => apply({...approval, policyPins:[]}));
  assert.equal(existsSync(writes), false);
  assert.throws(() => apply(approval));
  assert.equal(readFileSync(writes, "utf8"), "u0\n");
  assert.throws(() => run("readback", ...options));
  writeFileSync(abort, "");
  const partial = run("plan", "--output", join(home, "partial.json"));
  assert.equal(partial.planSHA256, approval.planSHA256);
  assert.deepEqual(partial.policyPins.filter(p=>p.before!==p.after).map(p=>p.name), [names[1]]);
  assert.throws(() => apply(approval));
  const changed = JSON.parse(readFileSync(matrix));
  const next = changed.find(policy=>policy.metadata.name===names[1]);
  next.metadata.resourceVersion = "3";
  writeFileSync(matrix, JSON.stringify(changed));
  assert.throws(() => apply(partial));
  assert.equal(readFileSync(writes, "utf8"), "u0\n");
  next.metadata.resourceVersion = "1";
  writeFileSync(matrix, JSON.stringify(changed));
  assert.equal(apply(partial).changed, 1);
  assert.equal(run("readback", ...options).phase, "EXACT_API_DESTINATIONS");
  assert.equal(readFileSync(writes, "utf8"), "u0\nu1\n");
});
