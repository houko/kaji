import { CheckIcon } from "./icons";

export function Points({ items }: { items: readonly string[] }) {
  return (
    <ul className="mt-7 grid gap-3.5">
      {items.map((item) => (
        <li key={item} className="flex gap-3 leading-relaxed">
          <CheckIcon className="mt-1 size-[1.125rem] text-azure" />
          {item}
        </li>
      ))}
    </ul>
  );
}
