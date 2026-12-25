import type { Metadata } from "next";
import "./globals.css";
export const metadata: Metadata = { title:"Aegis · Trading research dashboard", description:"Understand market activity, practice trades and safety status." };
export default function RootLayout({children}:{children:React.ReactNode}) {
  return <html lang="en"><body>{children}</body></html>;
}
