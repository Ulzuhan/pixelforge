import { useState, type CSSProperties } from "react";
import { accountLink, useCopy } from "@/app/i18n";
import { LandingSession } from "./landing-session";
import { IconArrow, IconArrowsH, IconBezier, IconScissors, IconShield } from "./icons";
import original from "@/images/headphones.webp";
import cutout from "@/images/cut.webp";

function Demonstration() {
  const { c } = useCopy();
  const [pos, setPos] = useState(47);
  const [background, setBackground] = useState("checker");
  return <section className="panel demo" aria-label={c.demo}>
    <div className={"sample " + background} style={{ "--pos": pos + "%" } as CSSProperties}>
      <img src={cutout} alt="" width="1152" height="768" draggable={false} />
      <img src={original} className="sample-original" alt={c.example} width="1152" height="768" draggable={false} />
      <span className="compare-label left-4">{c.before}</span>
      <span className="compare-label right-4">{c.after}</span>
      <span className="compare-line" aria-hidden />
      <span className="compare-handle" aria-hidden><IconArrowsH size={21} /></span>
      <input aria-label={c.slide} aria-valuetext={pos + "% " + c.original} type="range" min="0" max="100"
        value={pos} onChange={(e) => setPos(e.currentTarget.valueAsNumber)} />
    </div>
    <div className="demo-bar">
      <span><IconArrowsH size={19} />{c.slide}</span>
      <div role="group" aria-label={c.preview}>
        {([["checker", c.checker], ["paper", c.white], ["night", c.black], ["violet", c.violet]] as const).map(([name, label]) =>
          <button type="button" key={name} title={label} aria-label={label} aria-pressed={name === background}
            className={"swatch " + name} onClick={() => setBackground(name)} />)}
      </div>
    </div>
  </section>;
}

export function Landing({enrollUrl, accountSessionUrl, signedOut, signinError}: {
  enrollUrl?: string | null;
  accountSessionUrl?: string | null;
  signedOut?: boolean;
  signinError?: boolean;
}) {
  const { c, lang } = useCopy();
  const register = accountLink(enrollUrl, lang);
  return <main className="wrap landing">
    <section className="hero">
      <div className="pitch">
        <p className="eyebrow">KaiCorp Labs / Pixelforge</p>
        <h1>{c.hero}<br/><span>{c.hero2}</span></h1>
        <p className="lead">{c.lead}</p>
        {signinError && <p role="alert" className="mt-4 text-danger">{c.signinError}</p>}
        <LandingSession sessionUrl={accountSessionUrl} signedOut={signedOut} signinError={signinError}>
          <div className="access">
            <a className="btn btn-primary btn-lg" href="/api/auth/login">{c.enter} <IconArrow size={18} /></a>
            {register && <a className="quiet" href={register}>{c.request}</a>}
          </div>
        </LandingSession>
      </div>
      <Demonstration />
    </section>
    <div className="benefits">
      {([[IconScissors, c.cutout, c.cutDesc], [IconBezier, c.svg, c.svgDesc], [IconShield, c.temporary, c.tempDesc]] as const)
        .map(([Icon,title,body]) => <section key={title}>
          <span><Icon size={20}/></span><h2>{title}</h2><p>{body}</p>
        </section>)}
    </div>
  </main>;
}
