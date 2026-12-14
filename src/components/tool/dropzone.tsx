import { useCopy } from "@/app/i18n";
import { IconArrow, IconImage, IconUpload } from "../icons";
import sample from "@/images/headphones.webp";

export function Dropzone({ onOpen, onSample, active }: {
  onOpen: () => void;
  onSample: () => void;
  active: boolean;
}) {
  const { c } = useCopy();
  return <div className="panel empty">
    <button className="dropzone" data-active={active} onClick={onOpen} type="button">
      <span className="sheets" aria-hidden>
        <span className="sheet-back checker" />
        <span className="sheet-front"><IconImage size={38}/></span>
        <span className="sheet-plus">+</span>
      </span>
      <strong>{c.uploadTitle}</strong>
      <span>{c.uploadHint}</span>
      <span className="btn btn-primary"><IconUpload size={18}/>{c.choose}</span>
      <small>{c.formats}</small>
    </button>
    <button type="button" className="try" onClick={onSample}>
      <img src={sample} alt="" width="62" height="44"/>
      <span>{c.sample}</span><IconArrow size={18}/>
    </button>
  </div>;
}
