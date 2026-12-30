/** Of several questions of one kind only the answer to the newest counts. */
export class Latest {
  #n = 0;
  /** Begins a question; the result says whether it is still the newest. */
  begin(): () => boolean {
    const mine = ++this.#n;
    return () => mine === this.#n;
  }
  /** Whatever is still to come no longer counts. */
  drop(): void {
    this.#n++;
  }
}
